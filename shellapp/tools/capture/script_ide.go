package main

import (
	"os"
	"path/filepath"
	"time"
)

// ideScript is the second take: the editor-side of the app, the parts that
// make it a VS Code in the terminal. It runs on the same fixture plus the files
// ideFiles writes, with a YAML language extension installed live from Open VSX.
func ideScript() []scene {
	return []scene{
		{
			Name: "Source file", Caption: "Any file, highlighted",
			Focus: [4]int{0, 0, 0, 0},
			act: func(s *session) {
				s.wait(beat)
				s.clickOn("src/", 2, 0)
				s.wait(beat)
				s.clickOn("users.ts", 2, 0)
				s.wait(think)
			},
		},
		{
			Name: "Fold", Caption: "Folding",
			Focus: [4]int{34, 1, 98, 30},
			act: func(s *session) {
				s.key("alt+o")
				s.wait(think)
				s.key("alt+o")
				s.wait(hold)
			},
		},
		{
			Name: "Complete", Caption: "Completion as you type",
			Focus: [4]int{34, 1, 98, 34},
			act: func(s *session) {
				s.key("ctrl+g")
				s.typeText("31", 120*time.Millisecond)
				s.key("enter")
				s.wait(beat)
				s.key("end")
				s.key("enter")
				s.key("enter")
				s.typeText("export const admins = (u: User[]) => u.filter((x) => x.ro", 45*time.Millisecond)
				s.wait(think)
				s.key("enter")
				s.typeText(" === \"admin\");", 60*time.Millisecond)
				s.wait(hold)
			},
		},
		{
			Name: "Find in file", Caption: "Find",
			Focus: [4]int{34, 1, 98, 34},
			act: func(s *session) {
				s.key("ctrl+f")
				s.typeText("User", 90*time.Millisecond)
				s.wait(beat)
				s.key("enter")
				s.wait(beat)
				s.key("enter")
				s.wait(hold)
				s.key("esc")
			},
		},
		{
			Name: "Find file", Caption: "Find a file",
			Focus: [4]int{0, 0, 0, 0},
			act: func(s *session) {
				s.key("ctrl+p")
				s.wait(beat)
				s.typeText("crea", 140*time.Millisecond)
				s.wait(hold)
				s.key("esc")
			},
		},
		{
			Name: "Live grep", Caption: "Search every file",
			Focus: [4]int{0, 0, 0, 0},
			act: func(s *session) {
				s.key("alt+f")
				s.wait(beat)
				s.typeText("AUTH_TOKEN", 110*time.Millisecond)
				s.wait(think)
				s.key("esc")
			},
		},
		{
			Name: "Palette", Caption: "Command palette",
			Focus: [4]int{0, 0, 0, 0},
			act: func(s *session) {
				s.key("alt+p")
				s.wait(think)
				s.typeText("git", 150*time.Millisecond)
				s.wait(hold)
				s.key("esc")
				s.wait(beat)
			},
		},
		{
			Name: "Extensions", Caption: "VS Code extensions",
			Focus: [4]int{0, 0, 0, 0},
			act: func(s *session) {
				s.key("alt+x")
				s.waitFor("POPULAR", 20*time.Second)
				s.wait(think)
				// The pane under the pointer takes the keyboard: click into the search box first.
				s.clickOn("Search Open VSX", 2, 0)
				s.typeText("yaml", 150*time.Millisecond)
				s.waitFor("Red Hat", 20*time.Second)
				s.wait(hold)
				s.clickOn("YAML Language Support by Red Hat", 2, 0)
				s.wait(beat)
				s.key("enter")
				// Downloaded, verified, host started: the checklist reaches Active.
				s.waitFor("Uninstall", 120*time.Second)
				s.wait(think)
				s.key("tab")
				s.key("2")
				s.wait(think)
			},
		},
		{
			Name: "Diagnostics", Caption: "Language servers",
			Focus: [4]int{34, 1, 98, 34},
			act: func(s *session) {
				s.key("alt+x")
				s.wait(beat)
				s.clickOn("deploy/", 2, 0)
				s.wait(beat)
				s.clickOn("compose.yaml", 2, 0)
				// The language server starts on first open and reports a moment later.
				s.waitFor("unique", 30*time.Second)
				s.wait(hold)
				s.key("F8")
				s.wait(hold)
				s.key("alt+h")
				s.wait(think)
				s.key("esc")
			},
		},
		{
			Name: "Edit in the diff", Caption: "Edit inside the diff",
			Focus: [4]int{0, 1, 0, 34},
			act: func(s *session) {
				s.key("alt+g")
				s.wait(think)
				s.key("down")
				s.wait(beat)
				s.key("v")
				s.wait(hold)
				s.key("e")
				s.wait(beat)
				s.key("ctrl+g")
				s.typeText("3", 120*time.Millisecond)
				s.key("enter")
				s.key("end")
				s.typeText(" Every request is a file.", 55*time.Millisecond)
				s.wait(hold)
				s.key("esc")
				s.wait(beat)
			},
		},
		{
			Name: "Blame", Caption: "Blame",
			Focus: [4]int{0, 1, 0, 34},
			act: func(s *session) {
				s.key("5")
				s.wait(beat)
				s.clickOn("users.ts", 2, 0)
				s.wait(think)
				s.wait(beat)
			},
		},
		{
			Name: "Branches", Caption: "Branches",
			Focus: [4]int{0, 1, 0, 20},
			act: func(s *session) {
				s.key("3")
				s.wait(think)
				s.key("esc")
				s.wait(beat)
			},
		},
	}
}

// ideFiles adds a source file and a YAML file with a duplicate key, so the
// editor has real code to colour and the language server has something to flag.
func ideFiles(root string) error {
	for p, body := range map[string]string{
		"src/users.ts": `import { db } from "./db";

export interface User {
  id: number;
  name: string;
  email: string;
  role: "admin" | "member";
}

export async function listUsers(limit = 10): Promise<User[]> {
  const rows = await db.query("select * from users limit $1", [limit]);
  return rows.map(toUser);
}

export async function createUser(input: Omit<User, "id">): Promise<User> {
  const [row] = await db.query(
    "insert into users (name, email, role) values ($1, $2, $3) returning *",
    [input.name, input.email, input.role],
  );
  return toUser(row);
}

function toUser(row: Record<string, unknown>): User {
  return {
    id: Number(row.id),
    name: String(row.name),
    email: String(row.email),
    role: row.role === "admin" ? "admin" : "member",
  };
}
`,
		"src/db.ts": `export const db = {
  async query(sql: string, args: unknown[] = []): Promise<any[]> {
    return [];
  },
};
`,
		"deploy/compose.yaml": `services:
  api:
    image: acme/api:1.4
    ports:
      - "8080:8080"
    environment:
      BASE_URL: http://localhost:8080
      LOG_LEVEL: info
      LOG_LEVEL: debug
`,
	} {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			return err
		}
	}
	return nil
}
