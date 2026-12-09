"""The memory fix that lets training run on a 16 GB Mac (used by train.py).

Why it is needed: Qwen3.5 has two kinds of layers. Three in four are
"linear attention" layers, which carry a running memory (a 16x128x128 grid of
numbers) from one word to the next. The training library steps through the
words one at a time and keeps a copy of that memory for every word, so it can
learn from it afterwards. For a 1,500-word example that is tens of GB, and
the Mac ran out of memory before finishing a single example.

What this does instead: the same maths in chunks of 64 words, keeping one
copy per chunk. Same result, a small fraction of the memory: peak 7.9 GB for
a 2,048-word example. Only training changes; running the model does not.

    import memory_fix; memory_fix.patch()   # train.py does this

It checks itself against the library's own word-by-word version:
    .venv/bin/python training/memory_fix.py
"""
import mlx.core as mx
import mlx.nn as nn


def inv_unit_lower(L):
    """Inverse of unit lower-triangular L [..., n, n] (n a power of 2) by 2x2 blocks:
    [[A, 0], [C, D]]^-1 = [[A^-1, 0], [-D^-1 C A^-1, D^-1]]. Both halves recurse as one
    batch, so it is log2(n) levels of matmuls. (A power series of the strictly-lower part
    is exact too, but overflows fp32 when neighbouring keys are alike, as in real text.)"""
    n = L.shape[-1]
    if n == 1:
        return mx.ones_like(L)
    h = n // 2
    both = inv_unit_lower(mx.stack([L[..., :h, :h], L[..., h:, h:]]))
    a, d = both[0], both[1]
    c = -(d @ L[..., h:, :h] @ a)
    return mx.concatenate([mx.concatenate([a, mx.zeros_like(a)], -1), mx.concatenate([c, d], -1)], -2)


def chunked_gated_delta(q, k, v, log_g, beta, state=None, chunk=64):
    """q, k: [B,T,Hk,Dk] (normalised and scaled, as mlx-lm passes them);
    v: [B,T,Hv,Dv]; log_g, beta: [B,T,Hv]; state: [B,Hv,Dv,Dk] (mlx-lm layout).
    Returns y [B,T,Hv,Dv] and the final state in the same layout."""
    B, T, Hk, Dk = q.shape
    Hv, Dv = v.shape[-2:]
    if Hv // Hk > 1:
        q, k = mx.repeat(q, Hv // Hk, -2), mx.repeat(k, Hv // Hk, -2)
    f32 = mx.float32
    q, k, v = (x.transpose(0, 2, 1, 3).astype(f32) for x in (q, k, v))  # [B,H,T,D]
    log_g, beta = (x.transpose(0, 2, 1).astype(f32) for x in (log_g, beta))  # [B,H,T]
    pad = (-T) % chunk
    if pad:
        q, k, v = (mx.pad(x, [(0, 0), (0, 0), (0, pad), (0, 0)]) for x in (q, k, v))
        log_g, beta = (mx.pad(x, [(0, 0), (0, 0), (0, pad)]) for x in (log_g, beta))
    N = (T + pad) // chunk

    def chunks(x):
        return x.reshape(B, Hv, N, chunk, *x.shape[3:])

    k_beta, v_beta = chunks(k * beta[..., None]), chunks(v * beta[..., None])
    q, k, cum = chunks(q), chunks(k), mx.cumsum(chunks(log_g), axis=-1)  # cum: [B,H,N,C]

    idx = mx.arange(chunk)
    lower = idx[:, None] >= idx[None, :]
    strict = idx[:, None] > idx[None, :]
    diff = cum[..., :, None] - cum[..., None, :]
    decay = mx.where(lower, mx.exp(mx.where(lower, diff, 0)), 0)  # exp of non-positive only

    A = mx.where(strict, (k_beta @ k.swapaxes(-1, -2)) * decay, 0)
    attn = (q @ k.swapaxes(-1, -2)) * decay
    inv = inv_unit_lower(A + mx.eye(chunk, dtype=f32))

    e_cum = mx.exp(cum)[..., None]
    new_v = inv @ v_beta
    k_cumdecay = inv @ (k_beta * e_cum)
    qd = q * e_cum
    kd = k * mx.exp(cum[..., -1:] - cum)[..., None]
    chunk_decay = mx.exp(cum[..., -1])[..., None, None]

    S = mx.zeros((B, Hv, Dk, Dv), dtype=f32) if state is None else state.swapaxes(-1, -2).astype(f32)
    outs = []
    for i in range(N):
        v_new = new_v[:, :, i] - k_cumdecay[:, :, i] @ S
        outs.append(qd[:, :, i] @ S + attn[:, :, i] @ v_new)
        S = S * chunk_decay[:, :, i] + kd[:, :, i].swapaxes(-1, -2) @ v_new
    y = mx.stack(outs, axis=2).reshape(B, Hv, N * chunk, Dv)[:, :, :T]
    return y.transpose(0, 2, 1, 3).astype(v.dtype if v.dtype != f32 else q.dtype), S.swapaxes(-1, -2)


def patch():
    """Route mlx-lm's training path (use_kernel=False) for Qwen3.5 through the chunked form."""
    from mlx_lm.models import qwen3_5

    original = qwen3_5.gated_delta_update

    def update(q, k, v, a, b, A_log, dt_bias, state=None, mask=None, *, use_kernel=True,
               lower_bound=None, allow_neg_eigval=False):
        if use_kernel or mask is not None or lower_bound is not None:
            return original(q, k, v, a, b, A_log, dt_bias, state, mask, use_kernel=use_kernel,
                            lower_bound=lower_bound, allow_neg_eigval=allow_neg_eigval)
        beta = mx.sigmoid(b) * (2.0 if allow_neg_eigval else 1.0)
        log_g = -mx.exp(A_log.astype(mx.float32)) * nn.softplus(a + dt_bias)  # = log(compute_g)
        return chunked_gated_delta(q, k, v, log_g, beta, state)

    qwen3_5.gated_delta_update = update


if __name__ == "__main__":
    from mlx_lm.models.gated_delta import gated_delta_ops

    mx.random.seed(0)
    B, T, Hk, Hv, D = 1, 150, 2, 4, 32  # T not a multiple of 64: exercises padding
    q = mx.random.normal((B, T, Hk, D)); k = mx.random.normal((B, T, Hk, D))
    q = q / mx.linalg.norm(q, axis=-1, keepdims=True) * D**-0.5
    k = k / mx.linalg.norm(k, axis=-1, keepdims=True)
    v = mx.random.normal((B, T, Hv, D))
    log_g = -mx.random.uniform(0.01, 2.0, (B, T, Hv))
    beta = mx.random.uniform(0.0, 1.0, (B, T, Hv))
    s0 = mx.random.normal((B, Hv, D, D)) * 0.1

    def ref(v):
        return gated_delta_ops(q, k, v, mx.exp(log_g), beta, s0)

    def new(v):
        return chunked_gated_delta(q, k, v, log_g, beta, s0)

    def compare(label):
        (y1, s1), (y2, s2) = ref(v), new(v)
        gy = mx.random.normal(y1.shape)
        g1 = mx.grad(lambda v: (ref(v)[0] * gy).sum())(v)
        g2 = mx.grad(lambda v: (new(v)[0] * gy).sum())(v)
        for name, a, b in [("output", y1, y2), ("state", s1, s2), ("grad", g1, g2)]:
            err = mx.abs(a - b).max().item() / (mx.abs(a).max().item() + 1e-6)
            print(f"{label:12s} {name:6s} max rel diff {err:.2e}")
            assert err < 1e-3, (label, name)

    compare("random keys")
    # Real text: neighbouring keys nearly identical, beta near 1, little decay.
    k = mx.repeat(k[:, :1], T, axis=1) + 0.01 * mx.random.normal(k.shape)
    k = k / mx.linalg.norm(k, axis=-1, keepdims=True)
    beta = mx.random.uniform(0.9, 1.0, (B, T, Hv))
    log_g = -mx.random.uniform(0.0, 0.01, (B, T, Hv))
    compare("alike keys")
    print("ok: chunked matches mlx-lm's reference loop")
