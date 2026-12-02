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

// A session on a directory that holds the repositories of a ticket, and is
// none itself, picks them up as its agent changes files in them, and the
// side panels show the one picked in the repositories panel.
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

	// Picking mq points the files and changes at it. The looks started as
	// repositories joined are taken to have come back.
	m.refreshing = false
	cmd := m.showRepo(1)
	if m.project() != mq {
		t.Fatalf("shows %q", m.project())
	}
	msg := cmd().(refreshMsg)
	m.applyRefresh(msg)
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
	if m.repoCounts[build] != 1 || m.repoCounts[mq] != 2 {
		t.Errorf("counts: %v", m.repoCounts)
	}

	m.width, m.height = 140, 40
	if l := m.layout(); l.repos.h != 5 || l.files.y != l.repos.y+l.repos.h {
		t.Errorf("repositories panel at %+v, files at %+v", l.repos, l.files)
	}
	text := ansi.Strip(strings.Join(m.renderRepos(rect{w: 30, h: 5}), "\n"))
	for _, want := range []string{filepath.Base(home), "mq", "build", "•2"} {
		if !strings.Contains(text, want) {
			t.Errorf("repositories panel lacks %q:\n%s", want, text)
		}
	}

	// A note on a file of mq names it as the agent, in the session's
	// directory, finds it.
	m.openDiff(m.changes[0])
	if s.Unread(s.Key(mq, "src/x.erl")) {
		t.Error("opening the diff did not read it")
	}
	if key := s.Key(m.view.dir, m.view.path); key != filepath.Join("mq", "src", "x.erl") {
		t.Errorf("note key %q", key)
	}

	// The repositories are remembered.
	m.save()
	st, err := session.LoadState(session.StatePath(m.dir))
	if err != nil || len(st.Sessions) != 1 || len(st.Sessions[0].Repos) != 2 {
		t.Errorf("saved: %+v, %v", st.Sessions, err)
	}

	// Taking build out leaves mq shown.
	m.removeRepo(2)
	if m.confirm == nil {
		t.Fatal("removing a repository does not ask")
	}
	m.confirm.yes()
	if len(s.Repos) != 1 || m.project() != mq {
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

	// Without the setting, nothing is looked for.
	if m.scanRepos(s) != nil {
		t.Fatal("looked into the directory with scan_repos off")
	}
	m.cfg.ScanRepos = true
	m.applyReposFound(m.scanRepos(s)().(reposFoundMsg))
	got := []string{}
	for _, r := range s.Repos {
		got = append(got, filepath.Base(r.Dir))
	}
	if !slices.Equal(got, []string{"cybus-mq", "cybus-mq-build"}) {
		t.Fatalf("repositories: %v", got)
	}
	if m.project() != filepath.Join(home, "cybus-mq") {
		t.Errorf("shows %q", m.project())
	}
	// Once a run: a restart of the agent does not look again.
	if m.scanRepos(s) != nil {
		t.Error("looked into the directory twice")
	}
	// The next run finds the same ones, and shows the first again.
	s.Shown = ""
	m.applyReposFound(reposFoundMsg{s.ID, reposIn(home)})
	if len(s.Repos) != 2 || m.project() != filepath.Join(home, "cybus-mq") {
		t.Errorf("next run: %v, shows %q", s.Repos, m.project())
	}

	// A directory in a repository has no repositories of its own.
	if got := reposIn(filepath.Join(home, "cybus-mq")); got != nil {
		t.Errorf("inside a repository: %v", got)
	}
}
