import { test, expect, API, fillTab, openRequest, response, send, statusBadge, FOLDER_ONLY } from "./fixtures/test";
import { readFile, openFile } from "./fixtures/directory";

// The Capture tab: values from a 2xx response go to env.local.json and every
// other request uses them as <<NAME>>. The same rules run in the terminal app
// (shellapp/internal/hitfile/capture.go, shared cases in tests/unit/fixtures).
test.skip(({ browserName }) => browserName !== "chromium", FOLDER_ONLY);

const ME = JSON.stringify({ method: "GET", url: "<<BASE>>/echo", headers: { Authorization: "Bearer <<TOKEN>>", "X-Sid": "<<SID>>" }, params: {}, body: "", response: null }, null, 2);

test("log in once, then every request uses the captured token and cookie", async ({ page }) => {
  await openRequest(page, {
    method: "POST",
    url: "<<BASE>>/login",
    headers: { "Content-Type": "application/json" },
    body: '{"password":"pw"}',
    env: { BASE: API },
    files: { "hittable/me.hit": ME },
  });

  await fillTab(page, "capture", '{"TOKEN":"$.data.token","SID":"cookie:sid","RID":"header:X-Request-Id"}');
  await expect(page.getByRole("tab", { name: /Capture/ })).toContainText("3");
  await expect.poll(async () => JSON.parse(await readFile(page, "hittable/req.hit")).capture).toEqual({
    TOKEN: "$.data.token", SID: "cookie:sid", RID: "header:X-Request-Id",
  });

  await send(page);
  await expect(statusBadge(page)).toHaveText("200 OK");
  await expect(page.getByText("Captured RID, SID, TOKEN")).toBeVisible();
  await expect.poll(async () => JSON.parse(await readFile(page, "hittable/env.local.json"))).toEqual({
    RID: "req-e2e", SID: "sess-e2e-456", TOKEN: "tok-e2e-123",
  });
  expect(await readFile(page, "hittable/.gitignore")).toContain("env.local.json");

  await openFile(page, "hittable/me.hit");
  await send(page);
  await expect(statusBadge(page)).toHaveText("200 OK");
  await expect(response(page).getByText('"Bearer tok-e2e-123"')).toBeVisible();
  await expect(response(page).getByText('"sess-e2e-456"')).toBeVisible();
});

test("a failed login captures nothing and keeps the working token", async ({ page }) => {
  await openRequest(page, {
    method: "POST",
    url: "<<BASE>>/login",
    headers: { "Content-Type": "application/json" },
    body: '{"password":"wrong"}',
    env: { BASE: API },
    envLocal: { TOKEN: "still-good" },
  });
  await fillTab(page, "capture", '{"TOKEN":"$.token"}');
  await send(page);
  await expect(statusBadge(page)).toHaveText("401 Unauthorized");
  await expect(page.getByText(/Captured/)).toHaveCount(0);
  expect(JSON.parse(await readFile(page, "hittable/env.local.json"))).toEqual({ TOKEN: "still-good" });
});

test("rules that match nothing say why, and the Runner keeps keys it does not know", async ({ page }) => {
  await openRequest(page, {
    url: `${API}/users/1`,
    files: {
      "hittable/req.hit": JSON.stringify({ method: "GET", url: `${API}/users/1`, headers: {}, params: {}, body: "", capture: { X: "$.missing" }, response: null, future: { kept: true } }, null, 2),
    },
  });
  await page.getByRole("tab", { name: /Capture/ }).click();
  await expect(page.getByText("never committed")).toBeVisible();
  await send(page);
  await expect(page.getByText("Nothing captured")).toBeVisible();
  await expect(page.getByText(/X: \$\.missing matched nothing/)).toBeVisible();

  await fillTab(page, "params", '{"q":"1"}');
  await expect.poll(async () => JSON.parse(await readFile(page, "hittable/req.hit")).params).toEqual({ q: "1" });
  const saved = JSON.parse(await readFile(page, "hittable/req.hit"));
  expect(saved.future).toEqual({ kept: true });
  expect(saved.capture).toEqual({ X: "$.missing" });
});
