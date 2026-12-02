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
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/henomis/cicoria/internal/git"
	"github.com/henomis/cicoria/internal/session"
)

// A session on a directory that is in no repository works in the
// repositories inside it, such as the clones of one piece of work. The
// files panel shows the directory, each repository's folder with how many
// files it has changed; the changes and commits panels follow its cursor
// to the repository it is in, and show none while it is in none. A
// repository is found as the tree lists its folder, as the cursor reaches
// it, or as the agent changes a file in it, and is kept with the session,
// counted from the commit it was on then. Inside a repository, the first
// folder with a .git on the way down is the repository: others nested in
// it, such as the checkouts of its dependencies, are not looked for. A
// session on a directory in a repository works in that one, as before.

// repoMsg reports the repository a file the agent changed is in, looked up
// in the background.
type repoMsg struct {
	id string
	// root is the top of the repository, empty when the file is in none
	// inside the session's directory, and base the commit it is on.
	root, base string
}

// spans reports whether a session works in the repositories inside its
// directory: whether the directory is in none itself.
func (m *Model) spans(s *session.Session) bool {
	if m.homes == nil {
		m.homes = map[string]string{}
	}
	home, ok := m.homes[s.Dir]
	if !ok {
		home, _ = git.Root(s.Dir)
		m.homes[s.Dir] = home
	}
	return home == ""
}

// repoList returns every repository of a session, its own directory first.
func repoList(s *session.Session) []session.Repo {
	if s == nil {
		return nil
	}
	return append([]session.Repo{{Dir: s.Dir, Base: s.Base}}, s.Repos...)
}

// knownRepos returns the directories of the repositories the session on
// screen knows, or nil when it works in its directory's own.
func (m *Model) knownRepos() []string {
	s := m.current()
	if s == nil || !m.spans(s) {
		return nil
	}
	known := []string{}
	for _, r := range s.Repos {
		known = append(known, r.Dir)
	}
	return known
}

// otherRepos returns the repositories of the session on screen whose
// changes the side panels do not show, with the commit their changes are
// counted from in the view the session is in.
func (m *Model) otherRepos() []session.Repo {
	s := m.current()
	if s == nil || len(s.Repos) == 0 || !m.spans(s) {
		return nil
	}
	var others []session.Repo
	for _, r := range s.Repos {
		if r.Dir == s.Project() {
			continue
		}
		if s.Uncommitted {
			r.Base = ""
		}
		others = append(others, r)
	}
	return others
}

// repoAt returns the repository a path under top is in: the first
// directory on the way down from top that holds a .git, or nothing.
func repoAt(top, path string) string {
	rel, err := filepath.Rel(top, path)
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	dir := top
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		dir = filepath.Join(dir, part)
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
	}
	return ""
}

// reposListed returns the repositories whose folders a listing of the
// files under top shows, outside those already known, with the commit each
// is on. Listings name folders with a slash at the end, parents first.
func reposListed(top string, files, known []string) []session.Repo {
	var found []session.Repo
	for _, f := range files {
		if !strings.HasSuffix(f, "/") {
			continue
		}
		dir := filepath.Join(top, filepath.FromSlash(strings.TrimSuffix(f, "/")))
		if slices.ContainsFunc(known, func(k string) bool { return within(k, dir) }) {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
			continue
		}
		head, _ := git.Head(dir)
		found = append(found, session.Repo{Dir: dir, Base: head})
		known = append(known, dir)
	}
	return found
}

const (
	// repoWalkEvery is how often the directory of the session on screen is
	// walked for repositories not found yet, as one the agent cloned, or
	// changed through the shell, deeper than the tree was opened.
	repoWalkEvery = 30 * time.Second
	// maxRepoWalk is the most folders a walk looks into, so that a session
	// on a large directory stays quick.
	maxRepoWalk = 2000
)

// walkDue reports whether the directory the files panel shows is to be
// walked for repositories in this look, and if so records that it was.
func (m *Model) walkDue(dir string, known []string) bool {
	if known == nil {
		return false
	}
	if m.walked == nil {
		m.walked = map[string]time.Time{}
	}
	if time.Since(m.walked[dir]) < repoWalkEvery {
		return false
	}
	m.walked[dir] = time.Now()
	return true
}

// reposUnder walks top, breadth first and into at most limit folders, for
// the repositories in it outside those known, with the commit each is on.
// It does not go into a repository, nor into hidden folders or links.
func reposUnder(top string, known []string, limit int) []session.Repo {
	var found []session.Repo
	queue := []string{top}
	for seen := 0; len(queue) > 0 && seen < limit; seen++ {
		dir := queue[0]
		queue = queue[1:]
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			sub := filepath.Join(dir, e.Name())
			if slices.Contains(known, sub) {
				continue
			}
			if _, err := os.Stat(filepath.Join(sub, ".git")); err == nil {
				head, _ := git.Head(sub)
				found = append(found, session.Repo{Dir: sub, Base: head})
				continue
			}
			queue = append(queue, sub)
		}
	}
	return found
}

// within reports whether a path is dir or under it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// discover looks, in the background, for the repository inside the
// session's directory of a file the agent changed, when the session does
// not know it yet, so that its changes count from before them.
func (m *Model) discover(s *session.Session, file string) tea.Cmd {
	if isShell(s.Adapter) || !filepath.IsAbs(file) || !within(s.Dir, file) || s.RepoOf(file) != "" || !m.spans(s) {
		return nil
	}
	id, dir := s.ID, s.Dir
	return func() tea.Msg {
		msg := repoMsg{id: id, root: repoAt(dir, file)}
		if msg.root != "" {
			msg.base, _ = git.Head(msg.root)
		}
		return msg
	}
}

// applyRepo adds the repository of a file the agent changed to its session.
func (m *Model) applyRepo(msg repoMsg) tea.Cmd {
	s, _ := m.byID(msg.id)
	if s == nil || msg.root == "" || !s.AddRepo(msg.root, msg.base) {
		return nil
	}
	m.save()
	if s != m.current() {
		return nil
	}
	if cmd := m.followTree(); cmd != nil {
		return cmd
	}
	return m.refresh()
}

// followTree shows the changes of the repository the cursor of the files
// panel is in, finding it on the way when it is new, or none when it is in
// none. A session on a directory in a repository always shows that one.
func (m *Model) followTree() tea.Cmd {
	s := m.current()
	if s == nil || !m.spans(s) {
		return nil
	}
	row := m.tree().Selected()
	if row.Path == "" {
		return nil
	}
	file := filepath.Join(s.Dir, filepath.FromSlash(strings.TrimSuffix(row.Path, "/")))
	shown := s.RepoOf(file)
	if shown == "" {
		if root := repoAt(s.Dir, file); root != "" {
			head, _ := git.Head(root)
			if s.AddRepo(root, head) {
				m.save()
			}
			shown = root
		}
	}
	if shown == s.Shown {
		return nil
	}
	s.Shown = shown
	// The commits are those of the repository on screen.
	m.commit, m.log, m.logCursor, m.logTop = "", nil, 0, 0
	return m.showProject()
}

// fromTree turns a path from the top of the files panel into one from the
// top of the repository whose changes are shown, where the cursor of the
// files panel always is.
func (m *Model) fromTree(path string) string {
	if path == "" || m.filesDir() == m.project() {
		return path
	}
	rel, err := filepath.Rel(m.project(), filepath.Join(m.filesDir(), filepath.FromSlash(path)))
	if err != nil || !filepath.IsLocal(rel) {
		return path
	}
	return filepath.ToSlash(rel)
}

// inTree returns the path of a file of the session, by its key, from the
// top of the files panel, and whether it is in its tree.
func (m *Model) inTree(s *session.Session, key string) (string, bool) {
	rel, err := filepath.Rel(m.filesDir(), filepath.Join(s.Dir, key))
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}
