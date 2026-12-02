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

package git

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// repo creates a work tree with one commit.
func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	// Resolve symlinks so paths compare equal to what git reports.
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	gitCmd(t, dir, "init", "-q", "-b", "main")
	writeFile(t, dir, "kept.txt", "one\ntwo\nthree\n")
	writeFile(t, dir, "gone.txt", "bye\n")
	writeFile(t, dir, "old name.txt", "same content that stays\nacross the rename\n")
	writeFile(t, dir, ".gitignore", "ignored/\n")
	gitCmd(t, dir, "add", "-A")
	gitCmd(t, dir, "commit", "-q", "-m", "init")
	return dir
}

func gitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir,
		"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStatusAndDiff(t *testing.T) {
	dir := repo(t)
	writeFile(t, dir, "kept.txt", "one\n2\nthree\nfour\n")
	writeFile(t, dir, "sub/new.txt", "a\nb\n")
	writeFile(t, dir, "ignored/x.txt", "x\n")
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, dir, "mv", "old name.txt", "new name.txt")

	changes, err := Status(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Change{}
	for _, c := range changes {
		got[c.Path] = c
	}

	want := []struct {
		path           string
		mark           string
		added, deleted int
	}{
		{"kept.txt", "M", 2, 1},
		{"sub/new.txt", "?", 2, 0},
		{"gone.txt", "D", 0, 1},
		{"new name.txt", "R", 0, 0},
	}
	if len(got) != len(want) {
		t.Fatalf("changes = %+v", changes)
	}
	for _, w := range want {
		c, ok := got[w.path]
		if !ok {
			t.Errorf("%s missing from %+v", w.path, changes)
			continue
		}
		if c.Mark() != w.mark || c.Added != w.added || c.Deleted != w.deleted {
			t.Errorf("%s = %s +%d -%d; want %s +%d -%d", w.path, c.Mark(), c.Added, c.Deleted, w.mark, w.added, w.deleted)
		}
	}

	diff, err := Diff(dir, got["kept.txt"], "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "-two\n+2\n") || !strings.Contains(diff, "+four") {
		t.Errorf("tracked diff:\n%s", diff)
	}

	diff, err = Diff(dir, got["sub/new.txt"], "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "+a\n+b\n") {
		t.Errorf("untracked diff:\n%s", diff)
	}
}

func TestStatusSinceACommit(t *testing.T) {
	dir := repo(t)
	base, ok := Head(dir)
	if !ok || !Exists(dir, base) || Exists(dir, "0000000000000000000000000000000000000001") {
		t.Fatalf("Head = %q, %v", base, ok)
	}

	// Work that is committed, work that is not, and a new file.
	writeFile(t, dir, "kept.txt", "one\n2\nthree\n")
	gitCmd(t, dir, "mv", "old name.txt", "new name.txt")
	gitCmd(t, dir, "commit", "-q", "-a", "-m", "second")
	writeFile(t, dir, "kept.txt", "one\n2\nthree\nfour\n")
	writeFile(t, dir, "sub/new.txt", "a\n")
	if n := Commits(dir, base); n != 1 {
		t.Errorf("Commits = %d, want 1", n)
	}

	// Without a base only what is not committed counts.
	changes, err := Status(dir, "")
	if err != nil || len(changes) != 2 {
		t.Fatalf("uncommitted = %+v, %v", changes, err)
	}

	changes, err = Status(dir, base)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Change{}
	for _, c := range changes {
		got[c.Path] = c
	}
	if len(got) != 4 {
		t.Fatalf("since the base: %+v", changes)
	}
	if c := got["kept.txt"]; c.Mark() != "M" || c.Added != 2 || c.Deleted != 1 {
		t.Errorf("kept.txt = %+v", c)
	}
	if c := got["old name.txt"]; c.Mark() != "D" || c.Deleted != 2 {
		t.Errorf("old name.txt = %+v", c)
	}
	if c := got["new name.txt"]; c.Mark() != "A" || c.Added != 2 {
		t.Errorf("new name.txt = %+v", c)
	}
	if c := got["sub/new.txt"]; !c.Untracked() || c.Added != 1 {
		t.Errorf("sub/new.txt = %+v", c)
	}

	// The diff spans the commit and the work on top of it.
	diff, err := Diff(dir, got["kept.txt"], base)
	if err != nil || !strings.Contains(diff, "-two") || !strings.Contains(diff, "+four") {
		t.Errorf("diff since the base = %q, %v", diff, err)
	}
	diff, err = Diff(dir, got["kept.txt"], "")
	if err != nil || strings.Contains(diff, "-two") || !strings.Contains(diff, "+four") {
		t.Errorf("diff of what is not committed = %q, %v", diff, err)
	}
}

func TestStatusFromSubdirectory(t *testing.T) {
	dir := repo(t)
	writeFile(t, dir, "sub/new.txt", "a\n")
	writeFile(t, dir, "kept.txt", "changed\n")

	changes, err := Status(filepath.Join(dir, "sub"), "")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, c := range changes {
		paths = append(paths, c.Path)
	}
	if !slices.Equal(paths, []string{"../kept.txt", "new.txt"}) {
		t.Errorf("paths = %v", paths)
	}
}

func TestStatusBeforeFirstCommit(t *testing.T) {
	dir := t.TempDir()
	gitCmd(t, dir, "init", "-q")
	writeFile(t, dir, "a.txt", "x\ny\n")
	gitCmd(t, dir, "add", "a.txt")

	changes, err := Status(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Mark() != "A" || changes[0].Added != 2 {
		t.Fatalf("changes = %+v", changes)
	}
	diff, err := Diff(dir, changes[0], "")
	if err != nil || !strings.Contains(diff, "+x\n+y\n") {
		t.Errorf("diff = %q, %v", diff, err)
	}
}

func TestBranch(t *testing.T) {
	// A branch has its name before its first commit.
	dir := t.TempDir()
	gitCmd(t, dir, "init", "-q", "-b", "trunk")
	if got := Branch(dir); got != "trunk" {
		t.Errorf("branch before the first commit = %q", got)
	}

	dir = repo(t)
	gitCmd(t, dir, "switch", "-q", "-c", "feature/login")
	if got := Branch(dir); got != "feature/login" {
		t.Errorf("branch = %q", got)
	}

	// On no branch, the commit is what there is to say.
	gitCmd(t, dir, "switch", "-q", "--detach")
	head, _ := Head(dir)
	if got := Branch(dir); len(got) < 4 || !strings.HasPrefix(head, got) {
		t.Errorf("detached = %q, head %s", got, head)
	}

	if got := Branch(t.TempDir()); got != "" {
		t.Errorf("branch outside a repository = %q", got)
	}
}

func TestStatusOutsideRepository(t *testing.T) {
	if _, err := Status(t.TempDir(), ""); err == nil {
		t.Error("Status succeeded outside a repository")
	}
}

func TestFiles(t *testing.T) {
	dir := repo(t)
	writeFile(t, dir, "sub/new.txt", "a\n")
	writeFile(t, dir, "ignored/x.txt", "x\n")

	files, more, err := Files(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".gitignore", "gone.txt", "kept.txt", "old name.txt", "sub/new.txt"}
	if !slices.Equal(files, want) || more {
		t.Errorf("files = %v, more %v, want %v", files, more, want)
	}

	// What git ignores is listed apart, a directory without what it holds
	// until it is open.
	writeFile(t, dir, "ignored/deep/y.txt", "y\n")
	ignored := func(open ...string) []string {
		t.Helper()
		got, more := Ignored(dir, open)
		if more {
			t.Errorf("ignored %v: more", open)
		}
		return got
	}
	if got := ignored(); !slices.Equal(got, []string{"ignored/"}) {
		t.Errorf("ignored = %v", got)
	}
	want = []string{"ignored/", "ignored/deep/", "ignored/x.txt"}
	if got := ignored("ignored"); !slices.Equal(got, want) {
		t.Errorf("ignored, open = %v, want %v", got, want)
	}
	want = []string{"ignored/", "ignored/deep/", "ignored/deep/y.txt", "ignored/x.txt"}
	if got := ignored("ignored", "ignored/deep"); !slices.Equal(got, want) {
		t.Errorf("ignored, both open = %v, want %v", got, want)
	}

	// Outside a repository a directory is read only while it is open, so one
	// with its files deep inside is still listed.
	plain := t.TempDir()
	writeFile(t, plain, "a.txt", "")
	writeFile(t, plain, "d/b.txt", "")
	writeFile(t, plain, "z/p/q/x", "")
	writeFile(t, plain, ".hidden/c.txt", "")
	for _, c := range []struct {
		open []string
		want []string
	}{
		{nil, []string{"a.txt", "d/", "z/"}},
		{[]string{"d"}, []string{"a.txt", "d/", "d/b.txt", "z/"}},
		{[]string{"z", "z/p"}, []string{"a.txt", "d/", "z/", "z/p/", "z/p/q/"}},
	} {
		files, more, err = Files(plain, c.open)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(files, c.want) || more {
			t.Errorf("files outside a repository, open %v = %v, more %v, want %v", c.open, files, more, c.want)
		}
	}
	// A link to a directory is listed as a file, as git does, and is not
	// followed even when asked to open it.
	if err := os.Symlink(filepath.Join(plain, "d"), filepath.Join(plain, "link")); err != nil {
		t.Fatal(err)
	}
	files, _, err = Files(plain, []string{"link"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.txt", "d/", "link", "z/"}; !slices.Equal(files, want) {
		t.Errorf("files with a link = %v, want %v", files, want)
	}
	if got, _ := Ignored(plain, nil); got != nil {
		t.Errorf("ignored outside a repository = %v", got)
	}
	if _, _, err := Files(filepath.Join(plain, "a.txt"), nil); err == nil {
		t.Error("files of a regular file: no error")
	}

	// An open directory full of files stops the list, after the others.
	full := t.TempDir()
	for i := range maxWalk {
		writeFile(t, full, fmt.Sprintf("a/deep/%d", i), "")
	}
	writeFile(t, full, "z/x.txt", "")
	files, more, err = Files(full, []string{"a", "a/deep"})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != maxWalk || !more || !slices.Contains(files, "z/") {
		t.Errorf("files past the limit: %d, more %v, z/ listed: %v", len(files), more, slices.Contains(files, "z/"))
	}
}

func TestWorktree(t *testing.T) {
	dir := repo(t)
	path := filepath.Join(dir+".worktrees", "fix")
	if err := AddWorktree(dir, path); err != nil {
		t.Fatal(err)
	}
	// It is on the commit dir is on, and on no branch.
	if _, err := run(path, "symbolic-ref", "--quiet", "HEAD"); err == nil {
		t.Error("the work tree is on a branch")
	}
	if got, want := Branch(path), Branch(dir); got == want || !Exists(dir, got) {
		t.Errorf("commit = %q, branch of dir = %q", got, want)
	}
	if !OnBranch(path) {
		t.Error("the commit it starts from is on no branch")
	}
	// The main work tree is the same seen from either.
	for _, from := range []string{dir, path} {
		if got, ok := Main(from); !ok || got != dir {
			t.Errorf("main of %s = %q, %v", from, got, ok)
		}
	}
	if _, ok := Main(t.TempDir()); ok {
		t.Error("main outside a repository")
	}
	// A path that is taken is refused.
	if err := AddWorktree(dir, path); err == nil {
		t.Error("the work tree was made twice")
	}

	// Work that is not committed keeps the work tree.
	writeFile(t, path, "new.txt", "x\n")
	if Clean(path) {
		t.Error("clean with a new file")
	}
	if err := RemoveWorktree(path); err == nil {
		t.Fatal("removed with a new file in it")
	}
	gitCmd(t, path, "add", "-A")
	gitCmd(t, path, "commit", "-q", "-m", "work")
	if !Clean(path) {
		t.Error("not clean after the commit")
	}
	// A commit on no branch would go with the work tree, also once another
	// commit is checked out.
	if OnBranch(path) {
		t.Error("a commit on no branch is on one")
	}
	gitCmd(t, path, "checkout", "-q", "--detach", "HEAD~1")
	if OnBranch(path) {
		t.Error("a commit left on no branch is on one")
	}
	gitCmd(t, path, "checkout", "-q", "-")
	gitCmd(t, path, "switch", "-q", "-c", "fix")
	if !OnBranch(path) {
		t.Error("a commit on a branch is on none")
	}
	// One the branch left, by an amend, does not keep the work tree.
	gitCmd(t, path, "commit", "-q", "--amend", "-m", "work again")
	if !OnBranch(path) {
		t.Error("a commit the branch was amended from keeps the work tree")
	}
	if err := RemoveWorktree(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the work tree is still there")
	}
	// Its branch, and so the commit, stays.
	if !Exists(dir, "fix") {
		t.Error("the branch went with the work tree")
	}
}

func TestDiscardWorktree(t *testing.T) {
	dir := repo(t)
	path := filepath.Join(t.TempDir(), "wt")
	if err := AddWorktree(dir, path); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "new.txt", "x\n")
	writeFile(t, path, "kept.txt", "changed\n")
	if err := RemoveWorktree(path); err == nil {
		t.Fatal("removed with changes in it")
	}
	if err := DiscardWorktree(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the work tree is still there")
	}
	if paths, err := Worktrees(dir); err != nil || len(paths) != 0 {
		t.Errorf("worktrees after discarding = %v, %v", paths, err)
	}
}

// The work trees of a repository are the ones added to it, seen from any of
// them, and not one whose directory is gone.
func TestWorktrees(t *testing.T) {
	dir := repo(t)
	if got, err := Worktrees(dir); err != nil || got != nil {
		t.Errorf("worktrees of a repository without any = %v, %v", got, err)
	}
	a := filepath.Join(dir+".worktrees", "a")
	b := filepath.Join(dir+".worktrees", "b")
	for _, path := range []string{a, b} {
		if err := AddWorktree(dir, path); err != nil {
			t.Fatal(err)
		}
	}
	for _, from := range []string{dir, b} {
		if got, err := Worktrees(from); err != nil || !slices.Equal(got, []string{a, b}) {
			t.Errorf("worktrees from %s = %v, %v", from, got, err)
		}
	}
	if err := os.RemoveAll(a); err != nil {
		t.Fatal(err)
	}
	if got, err := Worktrees(dir); err != nil || !slices.Equal(got, []string{b}) {
		t.Errorf("worktrees with one gone = %v, %v", got, err)
	}
	if _, err := Worktrees(t.TempDir()); err == nil {
		t.Error("worktrees outside a repository")
	}
}

// The files a worktree needs are the ignored ones the include file names,
// and no others.
func TestIncluded(t *testing.T) {
	dir := repo(t)
	if got, err := Included(dir); err != nil || got != nil {
		t.Errorf("without an include file = %v, %v", got, err)
	}

	writeFile(t, dir, ".gitignore", "ignored/\n.env\n*.key\n")
	writeFile(t, dir, IncludeFile, ".env\nconfig/\nkept.txt\nloose.txt\n")
	writeFile(t, dir, ".env", "SECRET=1\n")
	writeFile(t, dir, "secret.key", "x\n")
	writeFile(t, dir, "loose.txt", "x\n")
	writeFile(t, dir, "ignored/config/local.toml", "x\n")
	writeFile(t, dir, "config/.env", "x\n")
	got, err := Included(dir)
	if err != nil {
		t.Fatal(err)
	}
	// secret.key is ignored but not named, kept.txt is tracked, loose.txt
	// is not ignored.
	if want := []string{".env", "config/.env", "ignored/config/local.toml"}; !slices.Equal(got, want) {
		t.Errorf("included = %v, want %v", got, want)
	}

	// Naming files that are not there gives none.
	writeFile(t, dir, IncludeFile, "missing.txt\n")
	if got, err := Included(dir); err != nil || got != nil {
		t.Errorf("with nothing to include = %v, %v", got, err)
	}
}

// A work tree with a file that cannot be deleted, ignored or not, is told
// apart before removing it, and so is what a removal leaves behind.
func TestWorktreeUndeletable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may delete anything")
	}
	dir := repo(t)
	writeFile(t, dir, ".gitignore", "build\n")
	gitCmd(t, dir, "add", "-A")
	gitCmd(t, dir, "commit", "-q", "-m", "ignore")
	path := filepath.Join(dir+".worktrees", "fix")
	if err := AddWorktree(dir, path); err != nil {
		t.Fatal(err)
	}
	if got := Undeletable(path); got != "" {
		t.Errorf("undeletable in a new work tree: %q", got)
	}
	writeFile(t, path, "build/out/a.o", "x\n")
	locked := filepath.Join(path, "build", "out")
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	if !Clean(path) {
		t.Error("an ignored file is a change")
	}
	if got := Undeletable(path); got != locked {
		t.Errorf("undeletable = %q, want %q", got, locked)
	}
	err := RemoveWorktree(path)
	if !errors.Is(err, ErrLeftBehind) {
		t.Fatalf("removing = %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error("nothing is left behind")
	}
}

func TestParseLog(t *testing.T) {
	out := "aaaa\x1faa\x1f1700000000\x1fsecond: with \x1f in it\x00bbbb\x1fbb\x1f1690000000\x1ffirst\x00"
	got := parseLog([]byte(out))
	if len(got) != 2 {
		t.Fatalf("got %d commits: %+v", len(got), got)
	}
	if got[0].Hash != "aaaa" || got[0].Short != "aa" || got[0].Subject != "second: with \x1f in it" || got[0].When.Unix() != 1700000000 {
		t.Errorf("first record: %+v", got[0])
	}
	if got[1].Subject != "first" {
		t.Errorf("second record: %+v", got[1])
	}
	if parseLog(nil) != nil {
		t.Error("no output should give no commits")
	}
}

func TestLogAndCommits(t *testing.T) {
	dir := repo(t)
	base, _ := Head(dir)
	writeFile(t, dir, "kept.txt", "one\ntwo\nthree\nfour\n")
	gitCmd(t, dir, "commit", "-q", "-am", "add four")
	writeFile(t, dir, "sub/new.txt", "hello\n")
	gitCmd(t, dir, "add", "-A")
	gitCmd(t, dir, "commit", "-q", "-m", "add new")

	log, err := Log(dir, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 2 || log[0].Subject != "add new" || log[1].Subject != "add four" {
		t.Fatalf("log: %+v", log)
	}
	if log[0].Short == "" || !strings.HasPrefix(log[0].Hash, log[0].Short) || log[0].When.IsZero() {
		t.Errorf("fields: %+v", log[0])
	}

	// A commit lists only its own files, with paths from the directory asked.
	changes, err := CommitStatus(filepath.Join(dir, "sub"), log[0].Hash)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Path != "new.txt" || changes[0].Mark() != "A" || changes[0].Added != 1 {
		t.Errorf("changes of the last commit: %+v", changes)
	}
	changes, err = CommitStatus(dir, log[1].Hash)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Path != "kept.txt" || changes[0].Mark() != "M" || changes[0].Added != 1 {
		t.Errorf("changes of the first commit: %+v", changes)
	}
	diff, err := CommitDiff(dir, log[1].Hash, "kept.txt")
	if err != nil || !strings.Contains(diff, "+four") || strings.Contains(diff, "new.txt") {
		t.Errorf("diff of kept.txt: %v\n%s", err, diff)
	}

	// The first commit of a repository is compared against nothing.
	changes, err = CommitStatus(dir, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 4 || changes[0].Mark() != "A" {
		t.Errorf("changes of the root commit: %+v", changes)
	}
	if diff, err := CommitDiff(dir, base, "gone.txt"); err != nil || !strings.Contains(diff, "+bye") {
		t.Errorf("diff in the root commit: %v\n%s", err, diff)
	}

	if log, err := Log(dir, "HEAD"); err != nil || len(log) != 0 {
		t.Errorf("nothing since HEAD: %v %+v", err, log)
	}
}

// Changed lists the files Status lists, in both views.
func TestChanged(t *testing.T) {
	dir := repo(t)
	base, _ := Head(dir)
	writeFile(t, dir, "kept.txt", "one\ntwo\nthree\nfour\n")
	writeFile(t, dir, "new.txt", "new\n")
	gitCmd(t, dir, "add", "kept.txt")
	gitCmd(t, dir, "commit", "-q", "-m", "more")
	writeFile(t, dir, "gone.txt", "changed\n")

	for _, b := range []string{"", base} {
		changes, err := Status(dir, b)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := Changed(dir, b)
		if !ok || len(got) != len(changes) {
			t.Fatalf("base %q: changed %v, status %v", b, got, changes)
		}
		for i := range got {
			if got[i].Path != changes[i].Path || got[i].Mark() != changes[i].Mark() {
				t.Errorf("base %q: changed %v, status %v", b, got[i], changes[i])
			}
		}
	}
	if _, ok := Changed(t.TempDir(), ""); ok {
		t.Error("changes outside a repository")
	}
}
