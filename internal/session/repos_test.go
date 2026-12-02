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

// The files of the repositories inside a session's directory are known by
// their path from it, and each is in the repository it is in, not in the
// directory's own.
func TestReposInDir(t *testing.T) {
	s := New("s1", "cc", "/w/cc-1", agent.NewClaude(nil))
	if !s.AddRepo("/w/cc-1/mq", "abc") || s.AddRepo("/w/cc-1/mq", "def") {
		t.Fatal("adding a repository twice")
	}
	s.AddRepo("/w/cc-1/build", "")
	now := time.Now()
	s.Apply(agent.Update{File: "/w/cc-1/mq/src/x.erl"}, true, now)
	s.Apply(agent.Update{File: "/w/cc-1/notes.md"}, true, now)
	s.Apply(agent.Update{File: "/w/elsewhere/y.go"}, true, now)

	if len(s.Touched) != 2 {
		t.Errorf("touched: %v", s.Touched)
	}
	if got := s.Key("/w/cc-1/mq", "src/x.erl"); got != "mq/src/x.erl" {
		t.Errorf("key of a file of mq: %q", got)
	}
	if got := s.Key("/w/cc-1", "notes.md"); got != "notes.md" {
		t.Errorf("key of a file of the directory: %q", got)
	}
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

	// A note names the file as the agent, working in the directory, does.
	note := Note{Path: s.Key("/w/cc-1/mq", "src/x.erl"), From: 3, To: 3, Text: "why?"}
	if got := note.Where(); got != "mq/src/x.erl:3" {
		t.Errorf("note names %q", got)
	}
}

// The side panels show the changes of the directory or of one of its
// repositories, each with the commit its changes are counted from.
func TestShownRepo(t *testing.T) {
	s := New("s1", "cc", "/w/cc-1", agent.NewClaude(nil))
	s.Base = "base-dir"
	s.AddRepo("/w/cc-1/lib", "base-lib")

	if s.Project() != "/w/cc-1" || s.ProjectBase() != "base-dir" {
		t.Errorf("shows %q from %q", s.Project(), s.ProjectBase())
	}
	s.Shown = "/w/cc-1/lib"
	if s.Project() != "/w/cc-1/lib" || s.ProjectBase() != "base-lib" {
		t.Errorf("shows %q from %q", s.Project(), s.ProjectBase())
	}
	s.SetProjectBase("new-lib")
	if s.Repos[0].Base != "new-lib" || s.Base != "base-dir" {
		t.Errorf("rebased the wrong one: %v, %q", s.Repos, s.Base)
	}
	s.Shown = "/w/gone"
	if s.Project() != "/w/cc-1" {
		t.Errorf("a repository the session does not have is shown: %q", s.Project())
	}
}
