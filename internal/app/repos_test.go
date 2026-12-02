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

	"github.com/henomis/cicoria/internal/session"
	"github.com/henomis/cicoria/internal/ui"
)

// gitRepo makes a repository with one commit at dir.
func gitRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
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

// discovered runs the look for the repository of a file the agent changed,
// as a hook would start it, and applies what it found.
func discovered(t *testing.T, m *Model, s *session.Session, file string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.Touch(file, now)
	if cmd := m.discover(s, file, now); cmd != nil {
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

// A session on a directory that holds the repositories of a ticket, and is
// none itself, picks them up as its agent changes files in them. The files
// panel shows the directory, and the changes follow its cursor to the
// repository it is in, or show none outside them.
func TestReposOfASession(t *testing.T) {
	m, s := historyModel(t)
	m.trees = map[string]*ui.Tree{}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.Dir = home
	mq, build := filepath.Join(home, "mq"), filepath.Join(home, "build")
	gitRepo(t, mq)
	gitRepo(t, build)

	discovered(t, m, s, filepath.Join(mq, "src", "x.erl"))
	discovered(t, m, s, filepath.Join(build, "Dockerfile"))
	discovered(t, m, s, filepath.Join(mq, "src", "y.erl"))
	discovered(t, m, s, filepath.Join(home, "notes.md"))
	got := []string{}
	for _, r := range s.Repos {
		got = append(got, filepath.Base(r.Dir))
		if r.Base == "" {
			t.Errorf("%s joined with no commit to count from", r.Dir)
		}
	}
	if !slices.Equal(got, []string{"mq", "build"}) {
		t.Fatalf("repositories: %v", got)
	}
	if !m.showsRepos() {
		t.Fatal("no repositories panel")
	}
	// The directory, in no repository, is not listed.
	rows := []string{}
	for _, r := range m.repoRows(s) {
		rows = append(rows, filepath.Base(r.Dir))
	}
	if !slices.Equal(rows, []string{"mq", "build"}) {
		t.Fatalf("rows %v", rows)
	}

	// The files panel shows the whole directory; the changes go where its
	// cursor goes.
	looked(t, m)
	if m.filesDir() != home {
		t.Fatalf("files of %q", m.filesDir())
	}
	cursorOn(t, m, "build")
	if m.project() != build {
		t.Errorf("on build/, changes of %q", m.project())
	}
	cursorOn(t, m, "notes.md")
	if m.project() != home || m.repo {
		t.Errorf("outside the repositories, changes of %q (repo %v)", m.project(), m.repo)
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
	if !s.Unread(s.Key(m.project(), "src/x.erl")) {
		t.Error("a file the agent changed in mq is not unread")
	}
	if len(m.repoChanges[build]) != 1 || len(m.repoChanges[mq]) != 2 {
		t.Errorf("changes by repository: %v", m.repoChanges)
	}

	// Inside mq, a file of the tree opens, and diffs, as a file of mq.
	m.tree().SetOpen(true)
	looked(t, m)
	cursorOn(t, m, "mq/src")
	m.tree().SetOpen(true)
	looked(t, m)
	cursorOn(t, m, "mq/src/x.erl")
	if p := m.fromTree("mq/src/x.erl"); p != "src/x.erl" {
		t.Errorf("from the tree: %q", p)
	}
	files := ansi.Strip(strings.Join(m.renderFiles(rect{w: 40, h: 12}), "\n"))
	// Every repository marks its changes in the tree, the one shown or not.
	marked := map[string]string{}
	for _, line := range strings.Split(files, "\n") {
		if f := strings.Fields(strings.Trim(line, "│")); len(f) >= 2 {
			marked[f[len(f)-2]] = f[len(f)-1]
		}
	}
	if marked["x.erl"] != "?" || marked["build/"] != "•" || marked["mq/"] != "•" || !strings.Contains(files, "Files · "+filepath.Base(home)) {
		t.Errorf("files panel:\n%s", files)
	}
	m.focus = focusFiles
	m.filesKey("d")
	if m.mode != modeView || m.view.dir != mq || m.view.path != "src/x.erl" {
		t.Fatalf("d opened %q in %q", m.view.path, m.view.dir)
	}
	if s.Unread(s.Key(mq, "src/x.erl")) {
		t.Error("opening the diff did not read it")
	}
	if key := s.Key(m.view.dir, m.view.path); key != filepath.Join("mq", "src", "x.erl") {
		t.Errorf("note key %q", key)
	}
	m.closeView()

	m.width, m.height = 140, 40
	if l := m.layout(); l.repos.h != 4 || l.files.y != l.repos.y+l.repos.h {
		t.Errorf("repositories panel at %+v, files at %+v", l.repos, l.files)
	}
	text := ansi.Strip(strings.Join(m.renderRepos(rect{w: 30, h: 4}), "\n"))
	for _, want := range []string{"mq", "build", "•1"} {
		if !strings.Contains(text, want) {
			t.Errorf("repositories panel lacks %q:\n%s", want, text)
		}
	}

	// Picking build in the repositories panel puts the cursor on it.
	m.showRepo(1)
	looked(t, m)
	if m.project() != build || m.tree().Selected().Path != "build" {
		t.Errorf("picked build: changes of %q, cursor on %q", m.project(), m.tree().Selected().Path)
	}

	// A repository outside the directory, which the tree does not hold,
	// takes over the files panel when picked.
	away := filepath.Join(filepath.Dir(home), filepath.Base(home)+"-lib")
	gitRepo(t, away)
	t.Cleanup(func() { _ = os.RemoveAll(away) })
	discovered(t, m, s, filepath.Join(away, "lib.go"))
	m.showRepo(2)
	looked(t, m)
	if m.filesDir() != away || m.project() != away {
		t.Errorf("picked %s: files of %q, changes of %q", away, m.filesDir(), m.project())
	}
	m.showRepo(0)
	looked(t, m)
	if m.filesDir() != home || m.project() != mq || m.tree().Selected().Path != "mq" {
		t.Errorf("picked mq: files of %q, changes of %q, cursor on %q", m.filesDir(), m.project(), m.tree().Selected().Path)
	}

	// The repositories are remembered.
	m.save()
	st, err := session.LoadState(session.StatePath(m.dir))
	if err != nil || len(st.Sessions) != 1 || len(st.Sessions[0].Repos) != 3 {
		t.Errorf("saved: %+v, %v", st.Sessions, err)
	}

	// Taking build out leaves the cursor, and the changes, where they are.
	m.removeRepo(1)
	if m.confirm == nil {
		t.Fatal("removing a repository does not ask")
	}
	m.confirm.yes()
	if len(s.Repos) != 2 || m.project() != mq {
		t.Errorf("after removing build: %v, shows %q", s.Repos, m.project())
	}
}

// A session in a repository does not take that repository, or the files
// outside any, for another one.
func TestNoRepoForOwnFiles(t *testing.T) {
	m, s := historyModel(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.trees = map[string]*ui.Tree{}
	gitRepo(t, filepath.Join(dir, "api"))
	s.Dir = filepath.Join(dir, "api")

	discovered(t, m, s, filepath.Join(s.Dir, "main.go"))
	discovered(t, m, s, filepath.Join(dir, "scratch", "notes.md"))
	if len(s.Repos) != 0 {
		t.Errorf("repositories: %v", s.Repos)
	}
	// Once the session's own repository is known, its files are not looked
	// up again.
	if cmd := m.discover(s, filepath.Join(s.Dir, "other.go"), time.Now()); cmd != nil {
		t.Error("a file of the session's own repository is looked up again")
	}

	// A directory that is a repository heads the panel, and stays shown.
	lib := filepath.Join(dir, "lib")
	gitRepo(t, lib)
	discovered(t, m, s, filepath.Join(lib, "a.go"))
	rows := m.repoRows(s)
	if len(rows) != 2 || rows[0].Dir != s.Dir || rows[1].Dir != lib || m.project() != s.Dir {
		t.Errorf("rows %v, shows %q", rows, m.project())
	}
}

// A session opened on a directory that holds repositories, and is in none,
// has them from the start, and shows the first.
func TestReposFoundInDir(t *testing.T) {
	m, s := historyModel(t)
	m.trees = map[string]*ui.Tree{}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.Dir = home
	gitRepo(t, filepath.Join(home, "cybus-mq-build"))
	gitRepo(t, filepath.Join(home, "cybus-mq"))
	if err := os.MkdirAll(filepath.Join(home, "perf"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Without the setting, only whether the directory is in a repository is
	// looked at.
	if msg := m.scanRepos(s)().(reposFoundMsg); msg.home != "" || len(msg.repos) != 0 {
		t.Fatalf("with scan_repos off: %+v", msg)
	}
	m.scanned = nil
	m.cfg.ScanRepos = true
	m.applyReposFound(m.scanRepos(s)().(reposFoundMsg))
	got := []string{}
	for _, r := range s.Repos {
		got = append(got, filepath.Base(r.Dir))
	}
	if !slices.Equal(got, []string{"cybus-mq", "cybus-mq-build"}) {
		t.Fatalf("repositories: %v", got)
	}
	// The cursor of the files panel starts on the first repository.
	looked(t, m)
	if m.project() != filepath.Join(home, "cybus-mq") {
		t.Errorf("shows %q", m.project())
	}
	// Once a run: a restart of the agent does not look again.
	if m.scanRepos(s) != nil {
		t.Error("looked into the directory twice")
	}
	// The next run finds the same ones, and shows the first again.
	s.Shown = ""
	m.applyReposFound(reposFoundMsg{id: s.ID, repos: reposIn(home)})
	if len(s.Repos) != 2 || m.project() != filepath.Join(home, "cybus-mq") {
		t.Errorf("next run: %v, shows %q", s.Repos, m.project())
	}

	// A directory in a repository has no repositories of its own.
	if got := reposIn(filepath.Join(home, "cybus-mq")); got != nil {
		t.Errorf("inside a repository: %v", got)
	}
}
