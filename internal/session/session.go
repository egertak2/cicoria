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

// Package session tracks the agents running in the workspace.
package session

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/henomis/cicoria/internal/agent"
	"github.com/henomis/cicoria/internal/term"
)

const (
	// echoWindow is how long output after a key press is taken for echo
	// rather than for the agent working.
	echoWindow = 300 * time.Millisecond
	// quietAfter is how long without output until a session counts as idle.
	quietAfter = 1500 * time.Millisecond
	// stallAfter is how long an agent that says it is working can go without
	// a sign of life before that is doubted. A working agent keeps drawing.
	stallAfter = 30 * time.Second
)

// Session is one agent and its terminal.
type Session struct {
	ID   string
	Name string
	// Dir is the directory the agent works in.
	Dir     string
	Adapter agent.Adapter
	// Conversation is the agent's own name for the conversation it is in,
	// when it is not ID: what to continue the next time.
	Conversation string
	// Base is the commit the work tree was on when the session was created:
	// what its changes are counted from. It is empty outside a repository.
	Base string
	// Worktree is the top of the git worktree that was made for the session,
	// when one was: what to offer to remove when the session is closed.
	Worktree string
	// Port is the first of the ports the session has to itself, or 0 when
	// it has none.
	Port int
	// Repos are the other git repositories the session works in, next to
	// the one of Dir: those its agent changed files in, and those the user
	// added. Each counts its changes from the commit it was on then.
	Repos []Repo
	// Shown is the directory whose changes and commits the side panels
	// show: Dir, or the top of one of Repos. Empty means Dir. It is not
	// remembered.
	Shown string
	// Browse is the one of Repos outside Dir whose files the files panel
	// shows, picked in the repositories panel. Empty means Dir, whose tree
	// holds the others. It is not remembered.
	Browse string
	// Uncommitted narrows the changes shown to what is not committed. It
	// starts as the settings say.
	Uncommitted bool
	// Term is the agent's terminal. It is nil until Start succeeds.
	Term *term.Terminal
	// Err is why the agent could not be started, if it could not.
	Err error
	// Started is when the agent was last started.
	Started time.Time

	Status agent.Status
	// Since is when the session got into its status.
	Since time.Time
	// Unseen marks a status change that happened while the session was not
	// the one on screen.
	Unseen bool
	// Touched records when the agent last changed each file, by path relative
	// to Dir.
	Touched map[string]time.Time
	// Read records when the user last opened the diff of each file. It is
	// not kept across runs, so after a restart no file is unread until the
	// agent changes it again.
	Read map[string]time.Time

	// Notes are remarks on lines of code, waiting to be sent to the agent.
	Notes []Note

	// Queue holds messages waiting to be sent to the agent, one per turn.
	Queue []Message
	// Paused holds the queue back.
	Paused bool
	// Answer is what the agent said at the end of its last turn, for the
	// agents that tell.
	Answer string
	// Web says the session is shared in the web cockpit, and WebWatch that
	// the page may only watch it and queue messages: what the agent is sent
	// at once, keys included, is left to the terminal.
	Web      bool
	WebWatch bool
	// Tool is the tool the agent is about to use, while it waits to run, and
	// Question what the agent asks while it needs input, when it tells.
	Tool     agent.Tool
	Question string
	// Setup says the session runs the setup of a worktree: it closes when
	// its command ends, however soon. It is not remembered.
	Setup bool

	// Answering is the question of another session the agent is working on:
	// what it says at the end of its turn goes back there.
	Answering *Message
	// asked is how far the turn for that question got.
	asked struct {
		// started says the agent took the question; prompt is its name for
		// it, when it tells.
		started bool
		prompt  string
	}

	// OnStatus, when set, is told each time the session gets into another
	// status, as the history of the workspace is kept.
	OnStatus func(*Session)

	lastInput  time.Time
	lastOutput time.Time
}

// Repo is a git repository a session works in besides the one of its
// directory.
type Repo struct {
	// Dir is the top of the repository's work tree.
	Dir string `json:"dir"`
	// Base is the commit the work tree was on when it joined the session:
	// what its changes are counted from. Empty counts from nothing.
	Base string `json:"base,omitempty"`
}

// Message is one message of a queue.
type Message struct {
	Text string `json:"text"`
	// ReplyTo is the ID of the session the agent's answer goes back to, when
	// the message is a question asked from another session.
	ReplyTo string `json:"reply_to,omitempty"`
	// Then is what the session that asked is told to do with the answer.
	Then string `json:"then,omitempty"`
	// From says where the message came from when it was not typed into the
	// queue: review notes, a card, a question or its answer.
	From string `json:"from,omitempty"`
	// Sender is the ID of the session whose agent sent the message, when an
	// agent did rather than the user.
	Sender string `json:"sender,omitempty"`
}

// AgentPrompt writes a message an agent sent, for the agent it is sent to, so
// that it knows where it came from. sender is the name of the session that
// sent it; a question says that the answer goes back there.
func AgentPrompt(sender string, m Message) string {
	if m.ReplyTo != "" {
		return fmt.Sprintf("A question from the agent of the cicoria session %q. "+
			"What you say at the end of this turn goes back to it as your answer.\n\n%s", sender, m.Text)
	}
	return fmt.Sprintf("A message from the agent of the cicoria session %q:\n\n%s", sender, m.Text)
}

// UnmarshalJSON reads a message. Queues saved before a message could be a
// question hold its text alone.
func (m *Message) UnmarshalJSON(data []byte) error {
	if json.Unmarshal(data, &m.Text) == nil {
		return nil
	}
	type message Message
	return json.Unmarshal(data, (*message)(m))
}

// Answer writes what the session called from replied to a question, as a
// message for the session the question was asked from.
func Answer(from string, q Message, answer string) string {
	var b strings.Builder
	// The agent that asked is told so, not that the user did.
	asker := "I"
	if q.Sender != "" {
		asker = "You"
	}
	fmt.Fprintf(&b, "%s asked the session %q:\n", asker, from)
	quote(&b, q.Text)
	b.WriteString("\nIt answered:\n")
	quote(&b, answer)
	if q.Then != "" {
		b.WriteString("\n" + q.Then + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// quote writes a text as quoted lines.
func quote(b *strings.Builder, text string) {
	for line := range strings.SplitSeq(strings.TrimSpace(text), "\n") {
		b.WriteString(strings.TrimRight("> "+line, " ") + "\n")
	}
}

// Note is a remark of the user on some lines of a file.
type Note struct {
	// Path is the file, relative to the session's directory.
	Path string `json:"path"`
	// From and To are the first and last line the note is about. Removed
	// says they are lines of the file as it was, which the change took away.
	From    int  `json:"from"`
	To      int  `json:"to"`
	Removed bool `json:"removed,omitempty"`
	// Quote is the lines themselves, as they were shown.
	Quote []string `json:"quote,omitempty"`
	Text  string   `json:"text"`
}

// Where names the lines a note is about, as in "api/auth.go:42-44".
func (n Note) Where() string {
	where := fmt.Sprintf("%s:%d", n.Path, n.From)
	if n.To > n.From {
		where += fmt.Sprintf("-%d", n.To)
	}
	if n.Removed {
		where += " (removed)"
	}
	return where
}

// Covers reports whether the note is about a line, given by its number in
// the old and in the new file, of which one may be missing.
func (n Note) Covers(path string, old, cur int) bool {
	line := cur
	if n.Removed {
		// A line that is still there is not one the change took away.
		if cur != 0 {
			return false
		}
		line = old
	}
	return n.Path == path && line >= n.From && line <= n.To && line > 0
}

// Review writes the notes as one message for the agent, file by file.
func Review(notes []Note) string {
	sorted := slices.Clone(notes)
	first := map[string]int{}
	for i, n := range sorted {
		if _, ok := first[n.Path]; !ok {
			first[n.Path] = i
		}
	}
	slices.SortStableFunc(sorted, func(a, b Note) int {
		if a.Path != b.Path {
			return first[a.Path] - first[b.Path]
		}
		return a.From - b.From
	})

	var b strings.Builder
	b.WriteString("Review notes:\n")
	for _, n := range sorted {
		b.WriteString("\n" + n.Where() + "\n")
		for _, q := range n.Quote {
			b.WriteString("> " + q + "\n")
		}
		b.WriteString(n.Text + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// New returns a session for the given agent, working in dir, that has not
// been started.
func New(id, name, dir string, a agent.Adapter) *Session {
	return &Session{ID: id, Name: name, Dir: dir, Adapter: a, Touched: map[string]time.Time{}}
}

// NewID returns a random UUID.
func NewID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Start launches the agent, replacing a terminal left by a previous run.
func (s *Session) Start(o agent.LaunchOpts, width, height int) error {
	if s.Term != nil {
		_ = s.Term.Close()
		s.Term = nil
	}

	o.SessionID, o.Dir, o.Resume, o.Port = s.ID, s.Dir, s.Conversation, s.Port
	t, err := term.Start(s.Adapter.Command(o), width, height)
	s.Err = err
	if err != nil {
		s.become(agent.Exited)
		return err
	}
	s.Term = t
	s.Started = time.Now()
	s.become(agent.Starting)
	s.Unseen = false
	return nil
}

// setStatus records a status and whether the user was looking.
func (s *Session) setStatus(st agent.Status, active bool) {
	if st == s.Status {
		return
	}
	// Starting work is not news; stopping or blocking is.
	if !active && st != agent.Working {
		s.Unseen = true
	}
	s.become(st)
}

// become records a status and when it began.
func (s *Session) become(st agent.Status) {
	if st != s.Status {
		s.Status, s.Since = st, time.Now()
		if s.OnStatus != nil {
			s.OnStatus(s)
		}
	}
}

// Apply records what the agent reported. active says whether the session is
// the one on screen.
func (s *Session) Apply(u agent.Update, active bool, now time.Time) {
	// Word from the agent is a sign of life, like its output.
	s.lastOutput = now
	if u.HasStatus && s.Status != agent.Exited {
		s.setStatus(u.Status, active)
	}
	// A tool waits from the moment the agent reports it until the agent
	// moves on; a question lasts as long as the need for input.
	if u.Tool.Name != "" {
		s.Tool = u.Tool
	} else if u.HasStatus && u.Status != agent.NeedsInput {
		s.Tool = agent.Tool{}
	}
	if u.HasStatus {
		s.Question = ""
		if u.Status == agent.NeedsInput {
			s.Question = u.Question
		}
	}
	if strings.TrimSpace(u.Answer) != "" {
		s.Answer = u.Answer
	}
	if u.Conversation != "" && u.Conversation != s.ID {
		s.Conversation = u.Conversation
	}
	if u.File != "" {
		s.Touch(u.File, now)
	}
}

// Touch records that the agent changed a file, given by its absolute path,
// when it is in the session's directory or in one of its repositories. It
// reports whether it was.
func (s *Session) Touch(file string, at time.Time) bool {
	key, ok := s.keyOf(file)
	if ok && at.After(s.Touched[key]) {
		s.Touched[key] = at
	}
	return ok
}

// keyOf returns the name a file, given by its absolute path, is known by in
// Touched, Read and Notes: its path relative to Dir. A file of one of Repos
// outside Dir has a path that climbs out of it, as the agent, working in
// Dir, would name it.
func (s *Session) keyOf(file string) (string, bool) {
	if rel, err := filepath.Rel(s.Dir, file); err == nil && filepath.IsLocal(rel) {
		return rel, true
	}
	if repo := s.RepoOf(file); repo != "" {
		if rel, err := filepath.Rel(s.Dir, file); err == nil {
			return rel, true
		}
	}
	return "", false
}

// Key returns the name of a file in Touched, Read and Notes, given by its
// path relative to dir: Dir, or the top of one of Repos.
func (s *Session) Key(dir, path string) string {
	if dir == s.Dir || dir == "" {
		return path
	}
	rel, err := filepath.Rel(s.Dir, filepath.Join(dir, path))
	if err != nil {
		return path
	}
	return rel
}

// In returns the path relative to dir of the file a key of Touched, Read or
// Notes names, and whether the file is under dir. dir is Dir or the top of
// one of Repos.
func (s *Session) In(dir, key string) (string, bool) {
	if dir == s.Dir || dir == "" {
		return key, filepath.IsLocal(key) && s.RepoOf(filepath.Join(s.Dir, key)) == ""
	}
	rel, err := filepath.Rel(dir, filepath.Join(s.Dir, key))
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	return rel, true
}

// RepoOf returns the top of the one of Repos a file, given by its absolute
// path, is in, the deepest when they nest, or nothing.
func (s *Session) RepoOf(file string) string {
	best := ""
	for _, r := range s.Repos {
		if rel, err := filepath.Rel(r.Dir, file); err == nil && (rel == "." || filepath.IsLocal(rel)) && len(r.Dir) > len(best) {
			best = r.Dir
		}
	}
	return best
}

// AddRepo adds a repository to the session, counted from base. It reports
// false when the session has it already.
func (s *Session) AddRepo(dir, base string) bool {
	if dir == "" || slices.ContainsFunc(s.Repos, func(r Repo) bool { return r.Dir == dir }) {
		return false
	}
	s.Repos = append(s.Repos, Repo{Dir: dir, Base: base})
	return true
}

// RemoveRepo drops one of Repos, and what is known of the files the agent
// changed in it. The side panels go back to Dir when they showed it.
func (s *Session) RemoveRepo(dir string) {
	i := slices.IndexFunc(s.Repos, func(r Repo) bool { return r.Dir == dir })
	if i < 0 {
		return
	}
	var gone []string
	for key := range s.Touched {
		if s.RepoOf(filepath.Join(s.Dir, key)) == dir {
			gone = append(gone, key)
		}
	}
	for _, key := range gone {
		delete(s.Touched, key)
		delete(s.Read, key)
	}
	s.Repos = slices.Delete(s.Repos, i, i+1)
	if s.Shown == dir {
		s.Shown = ""
	}
	if s.Browse == dir {
		s.Browse = ""
	}
}

// Project returns the directory the side panels show for the session: Dir,
// or the top of one of Repos.
func (s *Session) Project() string {
	if s.Shown != "" && slices.ContainsFunc(s.Repos, func(r Repo) bool { return r.Dir == s.Shown }) {
		return s.Shown
	}
	return s.Dir
}

// ProjectBase returns the commit the changes of the shown project are
// counted from.
func (s *Session) ProjectBase() string {
	if p := s.Project(); p != s.Dir {
		for _, r := range s.Repos {
			if r.Dir == p {
				return r.Base
			}
		}
	}
	return s.Base
}

// SetProjectBase changes the commit the changes of the shown project are
// counted from.
func (s *Session) SetProjectBase(base string) {
	p := s.Project()
	for i := range s.Repos {
		if s.Repos[i].Dir == p {
			s.Repos[i].Base = base
			return
		}
	}
	s.Base = base
}

// MarkRead records that the user opened the diff of a file.
func (s *Session) MarkRead(path string, now time.Time) {
	if s.Read == nil {
		s.Read = map[string]time.Time{}
	}
	s.Read[path] = now
}

// Unread reports whether the agent changed a file after the user last
// opened its diff. A file the agent has not changed in this run is not
// unread.
func (s *Session) Unread(path string) bool {
	at, ok := s.Touched[path]
	return ok && at.After(s.Read[path])
}

// UnreadCount is how many of the files the agent changed in this run the
// user has not opened since.
// shortcut: a file committed or reverted stops counting only once the
// session is on screen and its changes are read again; look at every
// session's changes if the meter misleads.
func (s *Session) UnreadCount() int {
	n := 0
	for path := range s.Touched {
		if s.Unread(path) {
			n++
		}
	}
	return n
}

// NoteInput records that the user typed into the session.
func (s *Session) NoteInput(now time.Time) {
	s.lastInput = now
	if !s.Adapter.ReportsStatus() && s.Status == agent.NeedsInput {
		s.become(agent.Idle)
	}
}

// NoteOutput records that the agent's screen changed. For agents that do not
// report their status, this is what it is guessed from.
func (s *Session) NoteOutput(active bool, now time.Time) {
	if s.Term == nil || s.Status == agent.Exited {
		return
	}
	if s.Adapter.ReportsStatus() {
		// The agent says itself what it does; its output only tells that it
		// is still there.
		s.lastOutput = now
		return
	}
	if s.Term.TakeBell() {
		s.setStatus(agent.NeedsInput, active)
		return
	}
	if now.Sub(s.lastInput) < echoWindow {
		return
	}
	s.lastOutput = now
	if s.Status != agent.NeedsInput {
		s.setStatus(agent.Working, active)
	}
}

// Tick lets time pass: a guessed "working" ends when the output goes quiet.
func (s *Session) Tick(active bool, now time.Time) {
	if s.Adapter.ReportsStatus() {
		// An agent that does not say when it is ready is taken to be once
		// it has drawn its screen.
		if s.Status == agent.Starting && !s.Adapter.ReportsReady() && s.lastOutput.After(s.Started) && now.Sub(s.lastOutput) > quietAfter {
			s.become(agent.Idle)
		}
		return
	}
	switch s.Status {
	case agent.Working:
		if now.Sub(s.lastOutput) > quietAfter {
			s.setStatus(agent.Idle, active)
		}
	case agent.Starting:
		s.become(agent.Idle)
	}
}

// Stalled reports whether an agent that says it is working has been silent
// for so long that it has probably stopped without saying so, as one whose
// turn the user interrupted does.
func (s *Session) Stalled(now time.Time) bool {
	return s.Adapter.ReportsStatus() && s.Status == agent.Working && now.Sub(s.lastOutput) > stallAfter
}

// Enqueue adds a message at the end of the queue.
func (s *Session) Enqueue(msg Message) {
	s.Queue = append(s.Queue, msg)
}

// Dequeue takes the first message off the queue.
func (s *Session) Dequeue() (Message, bool) {
	if len(s.Queue) == 0 {
		return Message{}, false
	}
	msg := s.Queue[0]
	s.Queue = s.Queue[1:]
	return msg, true
}

// RemoveQueued drops message i from the queue.
func (s *Session) RemoveQueued(i int) {
	if i >= 0 && i < len(s.Queue) {
		s.Queue = append(s.Queue[:i:i], s.Queue[i+1:]...)
	}
}

// MoveQueued swaps message i with its neighbour delta places away and
// returns where the message ended up.
func (s *Session) MoveQueued(i, delta int) int {
	j := i + delta
	if i < 0 || i >= len(s.Queue) || j < 0 || j >= len(s.Queue) {
		return i
	}
	s.Queue[i], s.Queue[j] = s.Queue[j], s.Queue[i]
	return j
}

// Ask records that the message just sent to the agent is a question from
// another session.
func (s *Session) Ask(q Message) {
	s.Answering = &q
	s.asked.started, s.asked.prompt = false, ""
}

// Settle follows the question of another session through the agent's turn.
// It returns the question once an update settles it, and whether the turn
// it started ended, which makes what the agent said its answer. A turn that
// failed, that the user stopped, or that gave way to another message has
// none.
func (s *Session) Settle(u agent.Update) (q *Message, answered bool) {
	q = s.Answering
	switch {
	case q == nil:
		return nil, false
	case u.Failed:
	case !s.asked.started:
		// What happens before the agent takes the question is about an
		// earlier turn.
		if u.TurnStarted {
			s.asked.started, s.asked.prompt = true, u.Prompt
		}
		return nil, false
	case u.TurnEnded:
		// An agent that names its messages says whose turn this was.
		answered = s.asked.prompt == "" || u.Prompt == "" || u.Prompt == s.asked.prompt
	case u.Interrupted:
	case u.TurnStarted && (s.asked.prompt == "" || u.Prompt == ""):
		// Another message was taken before the turn ended. With names, the
		// end of the turn tells whether it was still the question's.
	default:
		return nil, false
	}
	s.Answering = nil
	return q, answered
}

// CanSend reports whether the agent is there to receive a message.
func (s *Session) CanSend() bool {
	return s.Term != nil && s.Status != agent.Exited && len(s.Queue) > 0
}

// CanAutoSend reports whether the next queued message may go out without
// the user asking: only to an agent that says itself that it is idle.
func (s *Session) CanAutoSend() bool {
	return s.CanSend() && !s.Paused && s.Adapter.ReportsStatus() && s.Status == agent.Idle
}

// Sent records that a message was just handed to the agent, which is now
// taken to be working on it.
func (s *Session) Sent(now time.Time) {
	s.lastOutput = now
	s.become(agent.Working)
}

// Exit records that the agent's process ended.
func (s *Session) Exit(active bool) {
	s.Answering = nil
	s.setStatus(agent.Exited, active)
}

// Close stops the agent.
func (s *Session) Close() {
	if s.Term != nil {
		_ = s.Term.Close()
	}
}
