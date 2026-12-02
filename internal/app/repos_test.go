// Copyright 2026 Simone Vellei
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/henomis/cicoria/internal/agent"
	"github.com/henomis/cicoria/internal/ipc"
	"github.com/henomis/cicoria/internal/session"
	"github.com/henomis/cicoria/internal/ui"
)

// write writes a file, and the folders it is in.
func write(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// gitRepo makes a repository at dir, of what is there and a README, in one
// commit.
func gitRepo(t *testing.T, dir string) {
	t.Helper()
	write(t, filepath.Join(dir, "README"), "hi\n")
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"add", "."},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "init"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// edited writes a file as the agent would, and runs the look for its
// repository a hook would start.
func edited(t *testing.T, m *Model, s *session.Session, file string) {
	t.Helper()
	write(t, file, "x\n")
	now := time.Now()
	s.Apply(agent.Update{File: file}, true, now)
	if cmd := m.discover(s, file); cmd != nil {
		m.applyRepo(cmd().(repoMsg))
	}
}

// looked runs the looks at the project on screen the panels start, and
// applies them, as they would come back.
func looked(t *testing.T, m *Model) {
	t.Helper()
	m.refreshing = false
	cmd := m.refresh()
	for range 5 {
		if cmd == nil {
			return
		}
		msg, ok := cmd().(refreshMsg)
		if !ok {
			return
		}
		cmd = m.update(msg)
	}
	t.Fatal("the looks do not settle")
}

// cursorOn puts the cursor of the files panel on a row, by its path, and
// lets the changes follow, as a key in the panel would.
func cursorOn(t *testing.T, m *Model, path string) {
	t.Helper()
	for i, r := range m.tree().Rows() {
		if r.Path == path {
			m.tree().Cursor = i
			m.focus = focusFiles
			m.filesKey("")
			looked(t, m)
			return
		}
	}
	t.Fatalf("no row %q in %v", path, m.tree().Rows())
}

// opened opens the folder of the files panel at a path.
func opened(t *testing.T, m *Model, path string) {
	t.Helper()
	cursorOn(t, m, path)
	m.tree().SetOpen(true)
	looked(t, m)
}

// rowTails returns the text at the right edge of each row of the files
// panel, by the name on the row.
func rowTails(m *Model) (map[string]string, string) {
	text := ansi.Strip(strings.Join(m.renderFiles(rect{w: 40, h: 20}), "\n"))
	tails := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		inner := strings.Trim(line, "│")
		name, tail, _ := strings.Cut(strings.TrimLeft(inner, " ▸▾"), "  ")
		tails[name] = strings.TrimSpace(tail)
	}
	return tails, text
}

// tempDir returns a temporary directory with its links resolved, so that
// paths compare equal to what git reports.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// A session on a directory that holds the repositories of a ticket, and is
// none itself, finds them as the tree lists them. The files panel shows the
// directory, each repository's folder with its changes, and the changes
// follow its cursor to the repository it is in, or show none outside them.
func TestReposOfASession(t *testing.T) {
	m, s := historyModel(t)
	m.trees = map[string]*ui.Tree{}
	home := tempDir(t)
	s.Dir = home
	mq, build := filepath.Join(home, "mq"), filepath.Join(home, "build")
	write(t, filepath.Join(mq, ".gitignore"), "_build/\n")
	gitRepo(t, mq)
	gitRepo(t, build)
	write(t, filepath.Join(home, "notes.md"), "notes\n")

	// The tree lists both: they are found before anything happens in them,
	// and the cursor, on the first row, shows that one's changes.
	looked(t, m)
	got := []string{}
	for _, r := range s.Repos {
		got = append(got, filepath.Base(r.Dir))
		if r.Base == "" {
			t.Errorf("%s found with no commit to count from", r.Dir)
		}
	}
	if !slices.Equal(got, []string{"build", "mq"}) {
		t.Fatalf("repositories: %v", got)
	}
	if m.project() != build {
		t.Errorf("cursor on %q, changes of %q", m.tree().Selected().Path, m.project())
	}

	edited(t, m, s, filepath.Join(mq, "src", "x.erl"))
	edited(t, m, s, filepath.Join(mq, "src", "y.erl"))
	edited(t, m, s, filepath.Join(build, "Dockerfile"))

	cursorOn(t, m, "notes.md")
	changes := ansi.Strip(strings.Join(m.renderChanges(rect{w: 40, h: 6}), "\n"))
	if m.project() != home || !strings.Contains(changes, "Changes · no repository") || !strings.Contains(changes, "not in a repository") {
		t.Errorf("outside the repositories, changes of %q:\n%s", m.project(), changes)
	}
	cursorOn(t, m, "mq")
	if m.project() != mq {
		t.Fatalf("on mq/, changes of %q", m.project())
	}
	paths := []string{}
	for _, c := range m.changes {
		paths = append(paths, c.Path)
	}
	if !slices.Equal(paths, []string{"src/x.erl", "src/y.erl"}) {
		t.Errorf("changes of mq: %v", paths)
	}
	if changes := ansi.Strip(strings.Join(m.renderChanges(rect{w: 40, h: 6}), "\n")); !strings.Contains(changes, "Changes · mq (2)") {
		t.Errorf("changes panel:\n%s", changes)
	}

	// Each repository's folder says what it changed and what is unread.
	tails, text := rowTails(m)
	if tails["mq/"] != "2 •2" || tails["build/"] != "1 •1" || tails["notes.md"] != "" {
		t.Errorf("files panel:\n%s", text)
	}

	// Inside mq, a file of the tree opens, and diffs, as a file of mq, and
	// reading it counts.
	opened(t, m, "mq")
	opened(t, m, "mq/src")
	cursorOn(t, m, "mq/src/x.erl")
	if p := m.fromTree("mq/src/x.erl"); p != "src/x.erl" {
		t.Errorf("from the tree: %q", p)
	}
	m.focus = focusFiles
	m.filesKey("d")
	if m.mode != modeView || m.view.dir != mq || m.view.path != "src/x.erl" {
		t.Fatalf("d opened %q in %q", m.view.path, m.view.dir)
	}
	if key := s.Key(m.view.dir, m.view.path); key != filepath.Join("mq", "src", "x.erl") {
		t.Errorf("note key %q", key)
	}
	m.closeView()
	if tails, text := rowTails(m); tails["mq/"] != "2 •1" {
		t.Errorf("after reading x.erl:\n%s", text)
	}

	// The checkouts of mq's dependencies, nested in it, are not
	// repositories of the session.
	gitRepo(t, filepath.Join(mq, "_build", "lib", "dep"))
	looked(t, m)
	opened(t, m, "mq/_build")
	opened(t, m, "mq/_build/lib")
	cursorOn(t, m, "mq/_build/lib/dep")
	if len(s.Repos) != 2 || m.project() != mq {
		t.Errorf("in a dependency: %v, changes of %q", s.Repos, m.project())
	}

	// A repository deeper down, in a folder not opened yet, is found when
	// the agent changes a file in it.
	deep := filepath.Join(home, "more", "lib")
	gitRepo(t, deep)
	edited(t, m, s, filepath.Join(deep, "a.go"))
	if s.RepoOf(filepath.Join(deep, "a.go")) != deep {
		t.Errorf("not found from an edit: %v", s.Repos)
	}

	// The repositories are remembered.
	m.save()
	st, err := session.LoadState(session.StatePath(m.dir))
	if err != nil || len(st.Sessions) != 1 || len(st.Sessions[0].Repos) != 3 {
		t.Errorf("saved: %+v, %v", st.Sessions, err)
	}
}

// The cursor finds a repository the tree has not listed yet on its way down,
// as when a folder is opened before the look that would list it.
func TestRepoFoundByCursor(t *testing.T) {
	m, s := historyModel(t)
	m.trees = map[string]*ui.Tree{}
	home := tempDir(t)
	s.Dir = home
	looked(t, m)
	lib := filepath.Join(home, "lib")
	gitRepo(t, lib)
	m.tree().SetFiles([]string{"lib/"}, nil)

	cursorOn(t, m, "lib")
	if m.project() != lib || s.RepoOf(lib) != lib {
		t.Errorf("changes of %q, repositories %v", m.project(), s.Repos)
	}
}

// A session on a directory in a repository works in that one only, as
// before: nothing nested is looked for, and the panels look as they did.
func TestRepoDirAsBefore(t *testing.T) {
	m, s := historyModel(t)
	m.trees = map[string]*ui.Tree{}
	dir := filepath.Join(tempDir(t), "api")
	write(t, filepath.Join(dir, ".gitignore"), "vendor/\n")
	gitRepo(t, dir)
	gitRepo(t, filepath.Join(dir, "vendor", "lib"))
	s.Dir = dir

	edited(t, m, s, filepath.Join(dir, "main.go"))
	edited(t, m, s, filepath.Join(dir, "vendor", "lib", "a.go"))
	m.showIgnored = true
	looked(t, m)
	opened(t, m, "vendor")
	cursorOn(t, m, "vendor/lib")
	if len(s.Repos) != 0 || m.project() != dir {
		t.Errorf("repositories %v, changes of %q", s.Repos, m.project())
	}
	changes := ansi.Strip(strings.Join(m.renderChanges(rect{w: 40, h: 6}), "\n"))
	if !strings.Contains(changes, "Changes (1)") {
		t.Errorf("changes panel:\n%s", changes)
	}
}

// The folder of a repository is bold, before anything changed in it; a
// plain folder is not.
func TestRepoFolderBold(t *testing.T) {
	m, s := historyModel(t)
	m.trees = map[string]*ui.Tree{}
	home := tempDir(t)
	s.Dir = home
	gitRepo(t, filepath.Join(home, "clean"))
	write(t, filepath.Join(home, "plain", "a.txt"), "a\n")
	looked(t, m)
	cursorOn(t, m, "plain")

	rows := map[string]string{}
	for _, line := range m.renderFiles(rect{w: 40, h: 6}) {
		for _, name := range []string{"clean/", "plain/"} {
			if strings.Contains(ansi.Strip(line), name) {
				rows[name] = line
			}
		}
	}
	bold := func(line string) bool { return strings.Contains(line, "\x1b[1;") || strings.Contains(line, "\x1b[1m") }
	if !bold(rows["clean/"]) || bold(rows["plain/"]) {
		t.Errorf("clean: %q\nplain: %q", rows["clean/"], rows["plain/"])
	}
}

// The walk finds the repositories deep in plain folders, without going
// into a repository, a hidden folder, or past its limit.
func TestReposUnder(t *testing.T) {
	top := tempDir(t)
	gitRepo(t, filepath.Join(top, "a", "b", "deep"))
	gitRepo(t, filepath.Join(top, "r"))
	gitRepo(t, filepath.Join(top, "r", "nested"))
	gitRepo(t, filepath.Join(top, ".hidden", "x"))
	gitRepo(t, filepath.Join(top, "known"))
	write(t, filepath.Join(top, "plain", "f.txt"), "f\n")

	got := []string{}
	for _, r := range reposUnder(top, []string{filepath.Join(top, "known")}, maxRepoWalk) {
		got = append(got, strings.TrimPrefix(r.Dir, top+"/"))
		if r.Base == "" {
			t.Errorf("%s found with no commit", r.Dir)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"a/b/deep", "r"}) {
		t.Errorf("found %v", got)
	}
	// Looking into the top folder only finds what is right inside it.
	shallow := []string{}
	for _, r := range reposUnder(top, nil, 1) {
		shallow = append(shallow, strings.TrimPrefix(r.Dir, top+"/"))
	}
	slices.Sort(shallow)
	if !slices.Equal(shallow, []string{"known", "r"}) {
		t.Errorf("into one folder: %v", shallow)
	}
}

// A change made through the shell in a repository deep in plain folders,
// never browsed, is not missed: the walk after the turn finds the
// repository, and the closed folders above it say something changed.
func TestDeepRepoNoticed(t *testing.T) {
	m, s := historyModel(t)
	m.trees = map[string]*ui.Tree{}
	home := tempDir(t)
	s.Dir = home
	write(t, filepath.Join(home, "notes.md"), "notes\n")
	looked(t, m)

	lib := filepath.Join(home, "more", "deeper", "lib")
	gitRepo(t, lib)
	write(t, filepath.Join(lib, "made.go"), "package lib\n")
	looked(t, m)
	if s.RepoOf(lib) != "" {
		t.Fatal("walked again before it was due")
	}

	// The end of the agent's turn walks again at the next look.
	m.handleHook(ipc.Event{Session: s.ID, Payload: []byte(`{"hook_event_name":"Stop","last_assistant_message":"done"}`)})
	looked(t, m)
	if s.RepoOf(lib) != lib {
		t.Fatalf("not found after the turn: %v", s.Repos)
	}
	looked(t, m)
	if tails, text := rowTails(m); tails["more/"] != "•" {
		t.Errorf("the folder above the change says nothing:\n%s", text)
	}
}
