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

package session

import (
	"testing"
	"time"

	"github.com/henomis/cicoria/internal/agent"
)

// A file of a repository next to the session's directory is known by the
// path the agent, working in the directory, would give it.
func TestRepoBesideDir(t *testing.T) {
	s := New("s1", "api", "/w/api", agent.NewClaude(nil))
	now := time.Now()

	if s.Touch("/w/lib/a.go", now) {
		t.Fatal("a file of a repository the session does not have was recorded")
	}
	if !s.AddRepo("/w/lib", "abc") || s.AddRepo("/w/lib", "def") {
		t.Fatal("adding a repository twice")
	}
	if !s.Touch("/w/lib/a.go", now) || !s.Touch("/w/api/b.go", now) {
		t.Fatal("files of the session's repositories were not recorded")
	}
	if _, ok := s.Touched["../lib/a.go"]; !ok {
		t.Errorf("touched: %v", s.Touched)
	}
	if got := s.Key("/w/lib", "a.go"); got != "../lib/a.go" {
		t.Errorf("key of a file of the other repository: %q", got)
	}
	if got := s.Key("/w/api", "b.go"); got != "b.go" {
		t.Errorf("key of a file of the directory: %q", got)
	}
	if p, ok := s.In("/w/lib", "../lib/a.go"); !ok || p != "a.go" {
		t.Errorf("in the other repository: %q %v", p, ok)
	}
	if _, ok := s.In("/w/api", "../lib/a.go"); ok {
		t.Error("a file of the other repository counts as one of the directory")
	}
	if _, ok := s.In("/w/lib", "b.go"); ok {
		t.Error("a file of the directory counts as one of the other repository")
	}

	note := Note{Path: s.Key("/w/lib", "a.go"), From: 3, To: 3, Text: "why?"}
	if got := note.Where(); got != "../lib/a.go:3" {
		t.Errorf("note names %q", got)
	}
}

// A session opened on a directory that holds the repositories, and is none
// itself, sees their files in the repository each is in, not in its own.
func TestReposUnderDir(t *testing.T) {
	s := New("s1", "cc", "/w/cc-1", agent.NewClaude(nil))
	s.AddRepo("/w/cc-1/mq", "")
	s.AddRepo("/w/cc-1/build", "")
	s.Touch("/w/cc-1/mq/src/x.erl", time.Now())
	s.Touch("/w/cc-1/notes.md", time.Now())

	if p, ok := s.In("/w/cc-1/mq", "mq/src/x.erl"); !ok || p != "src/x.erl" {
		t.Errorf("in mq: %q %v", p, ok)
	}
	if _, ok := s.In("/w/cc-1", "mq/src/x.erl"); ok {
		t.Error("a file of mq counts as one of the directory")
	}
	if _, ok := s.In("/w/cc-1", "notes.md"); !ok {
		t.Error("a file of the directory itself is not in it")
	}
	if _, ok := s.In("/w/cc-1/build", "mq/src/x.erl"); ok {
		t.Error("a file of mq counts as one of build")
	}
	if got := s.RepoOf("/w/cc-1/mq/src/x.erl"); got != "/w/cc-1/mq" {
		t.Errorf("repository of a file: %q", got)
	}
	if got := s.RepoOf("/w/cc-1/mqx/y"); got != "" {
		t.Errorf("a sibling with a longer name is taken for mq: %q", got)
	}
}

// The side panels show the session's directory or one of its repositories,
// each with the commit its changes are counted from.
func TestShownRepo(t *testing.T) {
	s := New("s1", "api", "/w/api", agent.NewClaude(nil))
	s.Base = "base-api"
	s.AddRepo("/w/lib", "base-lib")

	if s.Project() != "/w/api" || s.ProjectBase() != "base-api" {
		t.Errorf("shows %q from %q", s.Project(), s.ProjectBase())
	}
	s.Shown = "/w/lib"
	if s.Project() != "/w/lib" || s.ProjectBase() != "base-lib" {
		t.Errorf("shows %q from %q", s.Project(), s.ProjectBase())
	}
	s.SetProjectBase("new-lib")
	if s.Repos[0].Base != "new-lib" || s.Base != "base-api" {
		t.Errorf("rebased the wrong one: %v, %q", s.Repos, s.Base)
	}
	s.Shown = "/w/gone"
	if s.Project() != "/w/api" {
		t.Errorf("a repository the session does not have is shown: %q", s.Project())
	}
}

// Removing a repository forgets what the agent changed in it, and the side
// panels go back to the directory.
func TestRemoveRepo(t *testing.T) {
	s := New("s1", "api", "/w/api", agent.NewClaude(nil))
	s.AddRepo("/w/lib", "")
	now := time.Now()
	s.Touch("/w/lib/a.go", now)
	s.Touch("/w/api/b.go", now)
	s.Shown = "/w/lib"
	if s.UnreadCount() != 2 {
		t.Fatalf("unread: %d", s.UnreadCount())
	}

	s.RemoveRepo("/w/lib")
	if len(s.Repos) != 0 || s.Shown != "" || s.Project() != "/w/api" {
		t.Errorf("after removing: %v, shown %q", s.Repos, s.Shown)
	}
	if s.UnreadCount() != 1 {
		t.Errorf("unread after removing: %d, %v", s.UnreadCount(), s.Touched)
	}
}
