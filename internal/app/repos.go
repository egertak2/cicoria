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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/henomis/cicoria/internal/git"
	"github.com/henomis/cicoria/internal/session"
	"github.com/henomis/cicoria/internal/ui"
)

// A session works in its directory and, next to it, in the other git
// repositories its agent changes files in or the user adds. The repositories
// panel lists them under the sessions, when there is more than one, and the
// files, changes and commits panels show the one picked there.

// repoMsg reports the repository a file the agent changed is in, looked up
// in the background.
type repoMsg struct {
	id   string
	file string
	at   time.Time
	// home is the top of the work tree of the session's directory, or
	// empty when it is in none; root the one of the file, and base the
	// commit it is on.
	home, root, base string
}

// reposFoundMsg carries the repositories right inside the directory of a
// session that is in none itself, such as one that holds the clones of a
// piece of work.
type reposFoundMsg struct {
	id    string
	repos []session.Repo
}

// scanRepos looks, once a run and in the background, for the repositories
// right inside the directory of a session that is in none itself.
func (m *Model) scanRepos(s *session.Session) tea.Cmd {
	if !m.cfg.ScanRepos || m.scanned[s.ID] {
		return nil
	}
	if m.scanned == nil {
		m.scanned = map[string]bool{}
	}
	m.scanned[s.ID] = true
	id, dir := s.ID, s.Dir
	return func() tea.Msg { return reposFoundMsg{id, reposIn(dir)} }
}

// reposIn returns the repositories right inside dir, in the order of their
// names, with the commit each is on. A directory that is in a repository
// has none of its own.
func reposIn(dir string) []session.Repo {
	if _, ok := git.Root(dir); ok {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var found []session.Repo
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		sub := filepath.Join(dir, e.Name())
		if _, err := os.Stat(filepath.Join(sub, ".git")); err != nil {
			continue
		}
		if root, ok := git.Root(sub); ok {
			head, _ := git.Head(root)
			found = append(found, session.Repo{Dir: root, Base: head})
		}
	}
	return found
}

// applyReposFound adds the repositories found in a session's directory to
// it, and shows the first: the directory itself, in no repository, has no
// changes to show.
func (m *Model) applyReposFound(msg reposFoundMsg) tea.Cmd {
	s, _ := m.byID(msg.id)
	if s == nil || len(msg.repos) == 0 {
		return nil
	}
	if m.homes == nil {
		m.homes = map[string]string{}
	}
	m.homes[s.Dir] = ""
	added := false
	for _, r := range msg.repos {
		added = s.AddRepo(r.Dir, r.Base) || added
	}
	if added {
		m.save()
	}
	if s.Shown == "" && len(s.Repos) > 0 {
		s.Shown = s.Repos[0].Dir
		if s == m.current() {
			m.commit, m.log, m.logCursor, m.logTop = "", nil, 0, 0
			return m.showProject()
		}
	}
	return nil
}

// repoList returns every repository of a session, its own directory first.
func repoList(s *session.Session) []session.Repo {
	if s == nil {
		return nil
	}
	return append([]session.Repo{{Dir: s.Dir, Base: s.Base}}, s.Repos...)
}

// otherRepos returns the repositories of the session on screen that the side
// panels do not show, with the commit their changes are counted from in the
// view the session is in.
func (m *Model) otherRepos() []session.Repo {
	s := m.current()
	if s == nil || len(s.Repos) == 0 {
		return nil
	}
	var others []session.Repo
	for _, r := range repoList(s) {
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

// showsRepos reports whether the repositories panel is on screen: the
// session on screen works in more than one.
func (m *Model) showsRepos() bool {
	s := m.current()
	return s != nil && len(s.Repos) > 0
}

// discover looks for the repository of a file the agent changed, when it
// is not one the session knows already, so that it can join the session.
func (m *Model) discover(s *session.Session, file string, at time.Time) tea.Cmd {
	if isShell(s.Adapter) || !filepath.IsAbs(file) || s.RepoOf(file) != "" {
		return nil
	}
	if home, ok := m.homes[s.Dir]; ok && home != "" && within(home, file) {
		return nil
	}
	id, dir := s.ID, s.Dir
	return func() tea.Msg {
		msg := repoMsg{id: id, file: file, at: at}
		msg.home, _ = git.Root(dir)
		// A file just written may be in a directory that is gone again.
		d := filepath.Dir(file)
		for {
			if fi, err := os.Stat(d); err == nil && fi.IsDir() {
				break
			}
			up := filepath.Dir(d)
			if up == d {
				return msg
			}
			d = up
		}
		if root, ok := git.Root(d); ok {
			msg.root = root
			msg.base, _ = git.Head(root)
		}
		return msg
	}
}

// within reports whether a path is dir or under it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// applyRepo adds the repository of a file the agent changed to its session,
// when it is not the one of the session's directory.
func (m *Model) applyRepo(msg repoMsg) tea.Cmd {
	s, _ := m.byID(msg.id)
	if s == nil {
		return nil
	}
	if m.homes == nil {
		m.homes = map[string]string{}
	}
	m.homes[s.Dir] = msg.home
	if msg.root == "" || msg.root == msg.home || !s.AddRepo(msg.root, msg.base) {
		return nil
	}
	s.Touch(msg.file, msg.at)
	m.save()
	m.say(fmt.Sprintf("%s also works in %s", s.Name, tilde(msg.root)))
	if s == m.current() {
		return m.refresh()
	}
	return nil
}

// showRepo points the side panels at repository i of the session on screen.
func (m *Model) showRepo(i int) tea.Cmd {
	s := m.current()
	repos := repoList(s)
	if i < 0 || i >= len(repos) {
		return nil
	}
	m.repoCursor = i
	s.Shown = ""
	if i > 0 {
		s.Shown = repos[i].Dir
	}
	// The commits are those of the repository on screen.
	m.commit, m.log, m.logCursor, m.logTop = "", nil, 0, 0
	return m.showProject()
}

// askAddRepo asks for a repository to add to the session on screen.
func (m *Model) askAddRepo() tea.Cmd {
	s := m.current()
	if s == nil {
		m.say(errNoSession.Error())
		return nil
	}
	id, base := s.ID, s.Dir
	p := &prompt{
		input:    ui.Input{Prompt: "add to " + s.Name + " the repository in: "},
		complete: func(text string) string { return completeDir(base, text) },
	}
	p.input.Set(tilde(filepath.Dir(base)) + "/")
	p.done = func(text string) tea.Cmd {
		s, _ := m.byID(id)
		if s == nil {
			return nil
		}
		dir, err := resolveDir(base, text)
		if err != nil {
			m.say(err.Error())
			return nil
		}
		root, ok := git.Root(dir)
		if !ok {
			m.say(tilde(dir) + " is not in a git repository")
			return nil
		}
		if home, _ := git.Root(s.Dir); root == home {
			m.say(tilde(root) + " is the repository of the session's own directory")
			return nil
		}
		head, _ := git.Head(root)
		if !s.AddRepo(root, head) {
			m.say(s.Name + " already works in " + tilde(root))
			return nil
		}
		m.save()
		if s != m.current() {
			return nil
		}
		m.focus = focusRepos
		return m.showRepo(len(s.Repos))
	}
	m.prompt = p
	return nil
}

// removeRepo takes repository i out of the session on screen, after asking.
// The session's own directory cannot go.
func (m *Model) removeRepo(i int) tea.Cmd {
	s := m.current()
	repos := repoList(s)
	if i <= 0 || i >= len(repos) {
		m.say("the session's own directory stays")
		return nil
	}
	id, dir := s.ID, repos[i].Dir
	m.confirm = &confirm{
		question: fmt.Sprintf("stop showing %s in %s? its files are not touched", filepath.Base(dir), s.Name),
		yes: func() tea.Cmd {
			s, _ := m.byID(id)
			if s == nil {
				return nil
			}
			s.RemoveRepo(dir)
			m.save()
			if s != m.current() {
				return nil
			}
			m.repoCursor = max(min(m.repoCursor, len(s.Repos)), 0)
			if len(s.Repos) == 0 && m.focus == focusRepos {
				m.focus = focusSessions
			}
			m.commit, m.log, m.logCursor, m.logTop = "", nil, 0, 0
			return m.showProject()
		},
	}
	return nil
}

func (m *Model) reposKey(key string) tea.Cmd {
	if m.panelKey(key) {
		return nil
	}
	n := len(repoList(m.current()))
	switch key {
	case "j", "down":
		m.repoCursor = max(min(m.repoCursor+1, n-1), 0)
	case "k", "up":
		m.repoCursor = max(m.repoCursor-1, 0)
	case "enter", "l", "right":
		return m.showRepo(m.repoCursor)
	case "a", "c":
		return m.askAddRepo()
	case "x":
		return m.removeRepo(m.repoCursor)
	}
	return nil
}

// shownRepo returns the row of the repository the side panels show.
func (m *Model) shownRepo() int {
	s := m.current()
	for i, r := range repoList(s) {
		if r.Dir == s.Project() {
			return i
		}
	}
	return 0
}

func (m *Model) renderRepos(r rect) []string {
	s := m.current()
	focused := m.focus == focusRepos
	repos := repoList(s)
	cursor := m.shownRepo()
	if focused {
		cursor = m.repoCursor
	}
	m.repoTop = ui.Window(cursor, m.repoTop, r.h-2, len(repos))
	shown := s.Project()

	var lines []string
	for i := m.repoTop; i < len(repos); i++ {
		dir := repos[i].Dir
		lead, name := " ", filepath.Base(dir)
		if dir == shown {
			lead, name = ui.Accent.Render("▸"), ui.Accent.Bold(true).Render(name)
		}
		row := lead + " " + name
		unread := 0
		for key := range s.Touched {
			if _, ok := s.In(dir, key); ok && s.Unread(key) {
				unread++
			}
		}
		if unread > 0 {
			row += ui.Accent.Render(fmt.Sprintf(" •%d", unread))
		}
		// How many files it has changed goes at the right edge.
		if n, ok := m.repoCounts[dir]; ok {
			tail := ui.Dim.Render(fmt.Sprint(n))
			if n > 0 {
				tail = ui.Warn.Render(fmt.Sprint(n))
			}
			if ansi.StringWidth(row)+ansi.StringWidth(tail)+1 < r.w-2 {
				row = ui.Fit(row, r.w-2-ansi.StringWidth(tail)) + tail
			}
		}
		lines = append(lines, ui.Selected(row, r.w-2, focused && i == m.repoCursor, true))
	}
	return ui.Box("Repos", lines, r.w, r.h, focused)
}
