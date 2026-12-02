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
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/henomis/cicoria/internal/git"
	"github.com/henomis/cicoria/internal/session"
	"github.com/henomis/cicoria/internal/ui"
)

// A session works in its directory and, next to it, in the other git
// repositories its agent changes files in or the user adds. The files panel
// shows the session's directory, repositories inside it included, and the
// changes and commits panels follow its cursor to the repository it is in:
// nothing when it is in none. The repositories panel, shown when there is
// more than one, lists them with their changes; picking one inside the
// directory moves the cursor there, and one outside it, which the tree does
// not hold, takes over the files panel. A directory that is in no
// repository is not listed.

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

// reposFoundMsg tells whether the directory of a session is in a repository
// and, with scan_repos, carries the repositories right inside it when it is
// in none, such as the clones of one piece of work.
type reposFoundMsg struct {
	id string
	// home is the top of the work tree of the session's directory, or
	// empty when it is in none.
	home  string
	repos []session.Repo
}

// scanRepos looks, once a run and in the background, whether the directory
// of a session is in a repository and, with scan_repos, for the
// repositories right inside it when it is in none.
func (m *Model) scanRepos(s *session.Session) tea.Cmd {
	if m.scanned[s.ID] {
		return nil
	}
	if m.scanned == nil {
		m.scanned = map[string]bool{}
	}
	m.scanned[s.ID] = true
	id, dir, scan := s.ID, s.Dir, m.cfg.ScanRepos
	return func() tea.Msg {
		msg := reposFoundMsg{id: id}
		msg.home, _ = git.Root(dir)
		if scan && msg.home == "" {
			msg.repos = reposIn(dir)
		}
		return msg
	}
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
// it and, when the directory is in no repository, shows one of them.
func (m *Model) applyReposFound(msg reposFoundMsg) tea.Cmd {
	s, _ := m.byID(msg.id)
	if s == nil {
		return nil
	}
	m.knowHome(s.Dir, msg.home)
	added := false
	for _, r := range msg.repos {
		added = s.AddRepo(r.Dir, r.Base) || added
	}
	if added {
		m.save()
	}
	return m.followRepos(s)
}

// knowHome records the top of the work tree of a session directory, or
// that it is in none.
func (m *Model) knowHome(dir, home string) {
	if m.homes == nil {
		m.homes = map[string]string{}
	}
	m.homes[dir] = home
}

// noRepo reports whether the directory of a session is known to be in no
// repository.
func (m *Model) noRepo(s *session.Session) bool {
	home, ok := m.homes[s.Dir]
	return ok && home == ""
}

// followRepos points the side panels at what the session shows, once its
// repositories changed, when it is on screen.
func (m *Model) followRepos(s *session.Session) tea.Cmd {
	if s != m.current() {
		return nil
	}
	if cmd := m.followTree(); cmd != nil {
		return cmd
	}
	if m.project() != m.shown {
		// The commits are those of the repository on screen.
		m.commit, m.log, m.logCursor, m.logTop = "", nil, 0, 0
	}
	return m.showProject()
}

// followTree shows the changes of the repository the cursor of the files
// panel is in, when that panel shows the session's directory: one of its
// repositories, or the directory's own, which has none to show when it is
// in no repository.
func (m *Model) followTree() tea.Cmd {
	s := m.current()
	if s == nil || m.filesDir() != s.Dir {
		return nil
	}
	row := m.tree().Selected()
	if row.Path == "" {
		return nil
	}
	shown := s.RepoOf(filepath.Join(s.Dir, filepath.FromSlash(strings.TrimSuffix(row.Path, "/"))))
	if shown == s.Shown || shown == "" && s.Project() == s.Dir {
		return nil
	}
	s.Shown = shown
	// The commits are those of the repository on screen.
	m.commit, m.log, m.logCursor, m.logTop = "", nil, 0, 0
	return m.showProject()
}

// syncTree puts the cursor of a tree just read on the repository whose
// changes are shown, when one was picked before the tree was there, or
// else shows the changes of the one the cursor is in.
func (m *Model) syncTree() tea.Cmd {
	s := m.current()
	if s != nil && s.Shown != "" && m.filesDir() == s.Dir {
		if rel, err := filepath.Rel(s.Dir, s.Shown); err == nil && filepath.IsLocal(rel) {
			m.tree().Reveal(filepath.ToSlash(rel))
			return nil
		}
	}
	return m.followTree()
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

// repoRows returns what the repositories panel lists: the session's own
// directory first, unless it is known to be in no repository, then its
// other repositories.
func (m *Model) repoRows(s *session.Session) []session.Repo {
	if s != nil && m.noRepo(s) {
		return slices.Clone(s.Repos)
	}
	return repoList(s)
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
	m.knowHome(s.Dir, msg.home)
	if msg.root == "" || msg.root == msg.home || !s.AddRepo(msg.root, msg.base) {
		return nil
	}
	s.Touch(msg.file, msg.at)
	m.save()
	m.say(fmt.Sprintf("%s also works in %s", s.Name, tilde(msg.root)))
	return m.followRepos(s)
}

// showRepo points the side panels at repository i of the session on screen.
func (m *Model) showRepo(i int) tea.Cmd {
	s := m.current()
	rows := m.repoRows(s)
	if i < 0 || i >= len(rows) {
		return nil
	}
	m.repoCursor = i
	dir := rows[i].Dir
	s.Browse, s.Shown = "", ""
	switch rel, err := filepath.Rel(s.Dir, dir); {
	case dir == s.Dir:
		// The cursor leaves a repository inside the directory for the top.
		if s.RepoOf(filepath.Join(s.Dir, filepath.FromSlash(strings.TrimSuffix(m.tree().Selected().Path, "/")))) != "" {
			m.tree().Cursor = 0
		}
	case err == nil && filepath.IsLocal(rel):
		// The tree holds it: the cursor goes there, and the changes follow.
		s.Shown = dir
		m.tree().Reveal(filepath.ToSlash(rel))
	default:
		// The tree does not: it takes over the files panel.
		s.Browse, s.Shown = dir, dir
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
		return m.showRepo(slices.IndexFunc(m.repoRows(s), func(r session.Repo) bool { return r.Dir == root }))
	}
	m.prompt = p
	return nil
}

// removeRepo takes repository i out of the session on screen, after asking.
// The session's own directory cannot go.
func (m *Model) removeRepo(i int) tea.Cmd {
	s := m.current()
	rows := m.repoRows(s)
	if i < 0 || i >= len(rows) {
		return nil
	}
	if rows[i].Dir == s.Dir {
		m.say("the session's own directory stays")
		return nil
	}
	id, dir := s.ID, rows[i].Dir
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
			m.repoCursor = max(min(m.repoCursor, len(m.repoRows(s))-1), 0)
			if len(s.Repos) == 0 && m.focus == focusRepos {
				m.focus = focusSessions
			}
			return m.followRepos(s)
		},
	}
	return nil
}

func (m *Model) reposKey(key string) tea.Cmd {
	if m.panelKey(key) {
		return nil
	}
	n := len(m.repoRows(m.current()))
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
	for i, r := range m.repoRows(s) {
		if r.Dir == s.Project() {
			return i
		}
	}
	return 0
}

func (m *Model) renderRepos(r rect) []string {
	s := m.current()
	focused := m.focus == focusRepos
	repos := m.repoRows(s)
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
		if changes, ok := m.repoChanges[dir]; ok {
			n := len(changes)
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
