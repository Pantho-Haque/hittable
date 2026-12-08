---
title: Project format
description: The on-disk format both apps share. A hittable/ folder, .hit request files, env.json for variables, markdown notes. Plain JSON, git-friendly, no database.
---

Hittable has no database and no hidden store. A project is a folder in your repository, and everything the web app and the terminal app know about your API lives in files you can read, diff and commit.

## Folder layout

`hittable init` in the terminal, or **Open a local folder** in the web app, scaffolds this:

```
<your repo>/
└── hittable/
    ├── env.json                 variables shared by every request in the folder
    ├── env.local.json           optional: machine-only values, layered over env.json
    ├── .gitignore               lists env.local.json
    ├── testcollection/
    │   └── test.hit             a real, runnable request
    └── notes/
        └── sample.md            markdown notes, rendered in both apps
```

Any folder under `hittable/` is a collection; collections nest. A request is a `.hit` file. Both apps read the folder as-is, in on-disk order, and never create files unless you ask.

## The `.hit` file

```json
{
  "method": "GET",
  "url": "<<BASE_URL>>/users/3",
  "headers": { "Authorization": "Bearer <<AUTH_TOKEN>>" },
  "params": {},
  "body": "",
  "response": null
}
```

| Field | Type | Rules |
| :--- | :--- | :--- |
| `method` | string | `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `HEAD`, `OPTIONS` |
| `url` | string | may contain `<<KEY>>` templates; a URL without `://` gets `http://` |
| `headers` | object | flat string → string, never an array |
| `params` | object | flat string → string; appended to the URL, URL-encoded, at send time |
| `body` | string | raw text, which may itself be escaped JSON, or empty; `@path` sends a file (below) |
| `capture` | object, optional | variable name → where its value comes from in the response (below); left out of the file when empty |
| `response` | object or `null` | `null` until the request has been sent at least once from this file |

Keys are written in this order. A key neither app knows is kept as written and saved after the known ones (sorted), so a file made by a newer version survives an edit in an older one.

### Capture: log in once, use the token everywhere

A request can save values from its response as variables. Every other request then uses them as `<<NAME>>`:

```json
{
  "method": "POST",
  "url": "<<BASE_URL>>/auth/login",
  "headers": { "Content-Type": "application/json" },
  "params": {},
  "body": "{\"email\":\"<<EMAIL>>\",\"password\":\"<<PASSWORD>>\"}",
  "capture": {
    "TOKEN": "$.data.accessToken",
    "SID": "cookie:sid",
    "TRACE": "header:X-Request-Id"
  },
  "response": null
}
```

```json
"headers": { "Authorization": "Bearer <<TOKEN>>" }
```

| Source | Takes |
| :--- | :--- |
| `$.path` | a value from the JSON body: `.key`, `['key']`, `[0]`, `[-1]`, `[*]`, `[1:3]`, `..key` (no filter expressions) |
| `header:Name` | a response header, any case |
| `cookie:name` | a cookie the response set |

- **Only a 2xx response captures.** A failed login never replaces a working token.
- **Values go to `hittable/env.local.json`**, merged with what is there, keys sorted. That file is layered over `env.json` and never committed, so the token stays on your machine and lasts until it expires. A broken `env.local.json` is left alone and nothing is saved.
- **A path must pick exactly one value.** No match, several matches, `null` or a body that is not JSON captures nothing for that name and says why; the other names still capture.
- **Text as sent:** strings as they are, numbers and booleans as text (`42`, `true`), objects and arrays as compact JSON.
- `HITTABLE_PRODUCTION` cannot be captured, so a response can never switch the production guard off.

Both apps edit this in a **Capture** tab next to Params, Headers and Body, and `hittable run` applies it too: `hittable run hittable/auth/login.hit hittable/users/` logs in first. The terminal app and the web app run the same test cases (`tests/unit/fixtures/capture.cases.json`), so a rule captures the same value in both.

### File uploads

Files are referenced from `body` with curl's `@` convention; no other keys are involved, so older versions of either app keep the file as it is.

- **Multipart.** With `Content-Type: multipart/form-data`, `body` is a JSON object of fields. A value starting with `@` is a file: `{"name": "Ada", "avatar": "@files/avatar.png"}`. The boundary is added when sending.
- **A file as the whole body.** `body` is exactly `@path` on one line, e.g. `"@files/report.pdf"` with `PUT`. The `Content-Type` header wins; without one it is guessed from the file name.
- Paths are relative to the `.hit` file's folder, and `<<KEY>>` works inside them. Optional `;type=image/png` and `;filename=me.png` follow the path, as in `curl -F`. `@@` at the start is a literal `@`.
- The web app copies files you pick from your computer into `hittable/files/`. It can't reach outside the workspace (no absolute paths); the terminal app can.

Example:

```json
{
  "method": "POST",
  "url": "<<BASE_URL>>/users/1/avatar",
  "headers": { "Content-Type": "multipart/form-data" },
  "params": {},
  "body": "{\"caption\": \"me\", \"avatar\": \"@../files/avatar.png;type=image/png\"}",
  "response": null
}
```

The full rules, shared by both apps, are in `docs/file-uploads.md` in the repository.

After a send, `response` holds the last result so it travels with the request:

```json
"response": {
  "data": { "id": 3, "name": "Clementine Bauch" },
  "status": 200,
  "statusText": "OK",
  "ok": true,
  "headers": { "content-type": "application/json; charset=utf-8" },
  "cookies": {},
  "durationMs": 182,
  "sizeBytes": 509
}
```

Files are written with two-space indentation and without HTML escaping, so `<<KEY>>` stays literal and diffs stay readable.

## `env.json` and templates

`hittable/env.json` is a flat map, shared by every `.hit` file anywhere under `hittable/`, however deeply nested:

```json
{
  "BASE_URL": "https://api.example.com",
  "AUTH_TOKEN": ""
}
```

`<<KEY>>` tokens in the URL, in header values, in param values and in the body are resolved against it **at send time only**. The template stays in the file. Neither app ever shows you, or writes back, an interpolated value, which is what makes the files safe to commit. An unknown key is left as the literal `<<KEY>>` so you notice it in the response.

Postman's `{{var}}` and Insomnia's `{{ _.var }}` become `<<var>>` on import and are translated back on export.

## Notes

Any `.md` file in the folder is a note. The terminal app renders it with a live preview (including Mermaid diagrams); the web app renders it with the same markdown flavour in its editor. Keep API docs next to the requests that exercise them.

## Sharing between the two apps

The terminal app and the web app open the same files with no conversion step. Edit a request in the browser, run it from the terminal; commit from the web app's GitHub workspace or the terminal's Git panel; your teammates `git pull` and open the folder in whichever tool they prefer. With a local folder, autosave in both apps writes on a short debounce, so switching tools mid-session is fine.

### `env.local.json`: values that stay out of git

`hittable/env.local.json` has the same flat shape as `env.json`, and its keys override `env.json`'s. Put the real tokens there and keep placeholders (or nothing) in `env.json`. Both apps read the two layered the same way. The web app adds `env.local.json` to `hittable/.gitignore` when it opens a local folder (appending, never rewriting the file), `hittable init` writes that line too, and a GitHub workspace never commits the file.

`HITTABLE_PRODUCTION` set to `true` in either file marks the environment as production: both apps then confirm before sending anything but `GET`, `HEAD` or `OPTIONS`.

A live example lives in this repository at `hittable/` (`env.json`, `testcollection/test.hit`, `notes/sample.md`).

## Import and export

Postman v2.1 and Insomnia v4 collections convert both ways with the terminal app. See [Import and export](/docs/import-export) for the mapping and what gets dropped.
