package editor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// githubHostKey pins github.com (https://api.github.com/meta, ssh_keys).
const githubHostKey = "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl\n"

// Repo publishes changes through the site's git repository, for a server that
// only has the built site: it keeps a clone of the source, commits each change
// and pushes it. The repository's CI then builds and deploys the site.
type Repo struct {
	URL          string        // git@github.com:owner/site.git
	Branch       string        // default "main"
	Dir          string        // the clone, created on the first start
	Key          string        // SSH private key (a deploy key with write access); "" = git's own configuration
	DeployedFile string        // holds the commit that is live, written by the deploy; optional
	Delay        time.Duration // wait after the last change before publishing (default 10s)
	Lock         sync.Locker   // held while the files are committed or rebased (Site.Locker)
	Log          func(format string, v ...any)

	runMu sync.Mutex // one sync at a time

	mu      sync.Mutex
	timer   *time.Timer
	running bool
	ready   bool
	fails   int
	onReady []func()
	st      BuildStatus
}

// Locker is held by every operation that writes the site's files.
func (s *Site) Locker() sync.Locker { return &s.mu }

// Start clones the repository (or brings the clone up to date) in the
// background and publishes changes a restart interrupted.
func (r *Repo) Start() {
	if r.Branch == "" {
		r.Branch = "main"
	}
	if r.Delay == 0 {
		r.Delay = 10 * time.Second
	}
	if r.Lock == nil {
		r.Lock = &sync.Mutex{}
	}
	go r.Run()
}

// Ready reports whether the source is there to be edited.
func (r *Repo) Ready() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.ready }

// WhenReady calls fn once the source is there.
func (r *Repo) WhenReady(fn func()) {
	r.mu.Lock()
	if !r.ready {
		r.onReady = append(r.onReady, fn)
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	fn()
}

// Status describes the last publication.
func (r *Repo) Status() BuildStatus {
	r.mu.Lock()
	st := r.st
	st.Changes = append([]string{}, r.st.Changes...)
	st.Running = r.running
	st.Pending = r.timer != nil && r.fails == 0
	ready := r.ready
	r.mu.Unlock()
	st.Enabled, st.Mode, st.Ready = true, "git", ready
	st.Command = "git push " + r.Branch
	if m := regexp.MustCompile(`github\.com[:/](.+?)(\.git)?$`).FindStringSubmatch(r.URL); m != nil {
		st.ActionsURL = "https://github.com/" + m[1] + "/actions"
	}
	if r.DeployedFile != "" && st.Commit != "" {
		if b, err := os.ReadFile(r.DeployedFile); err == nil {
			st.Tracked = true
			live := strings.TrimSpace(string(b))
			st.Live = live == st.Commit
			if !st.Live && commitRe.MatchString(live) {
				_, err := r.git("merge-base", "--is-ancestor", st.Commit, live)
				st.Live = err == nil
			}
		}
	}
	return st
}

var commitRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Note records a change that is published with the next one (an uploaded image
// is of no use before a page shows it).
func (r *Repo) Note(what string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.st.Changes = append(r.st.Changes, what)
}

// Changed records a change and publishes it a moment later.
func (r *Repo) Changed(what string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.st.Changes = append(r.st.Changes, what)
	r.fails = 0
	r.schedule(r.Delay)
}

func (r *Repo) schedule(d time.Duration) { // r.mu held
	if r.timer != nil {
		r.timer.Stop()
	}
	var t *time.Timer
	t = time.AfterFunc(d, func() {
		r.mu.Lock()
		if r.timer == t {
			r.timer = nil
		}
		r.mu.Unlock()
		r.Run()
	})
	r.timer = t
}

// Run publishes now.
func (r *Repo) Run() { _ = r.publish("") }

// Publish commits and pushes now. Without any change it still makes a commit,
// so that the site is built again (a scheduled post is due).
func (r *Repo) Publish(what string) error { return r.publish(what) }

func (r *Repo) publish(force string) error {
	r.runMu.Lock()
	defer r.runMu.Unlock()
	r.mu.Lock()
	r.running = true
	changes := r.st.Changes
	r.st.Changes = nil
	r.st.Started = time.Now()
	r.mu.Unlock()

	err := r.sync(changes, force)

	r.mu.Lock()
	r.running = false
	r.st.Finished = time.Now()
	r.st.OK = err == nil
	r.st.Error = ""
	var ready []func()
	if err != nil {
		r.st.Error = err.Error()
		r.st.Changes = append(changes, r.st.Changes...)
		// The change is safe in the clone: try again later, less and less often.
		r.fails++
		if r.timer == nil && r.fails <= 12 {
			r.schedule(min(time.Duration(r.fails)*time.Minute, 15*time.Minute))
		}
		if r.Log != nil {
			r.Log("editor: publish: %v", err)
		}
	} else {
		r.fails = 0
	}
	if r.ready {
		ready, r.onReady = r.onReady, nil
	}
	r.mu.Unlock()
	for _, fn := range ready {
		fn()
	}
	return err
}

func (r *Repo) sync(changes []string, force string) error {
	remote := "origin/" + r.Branch
	if !r.Ready() {
		if err := r.open(); err != nil {
			return err
		}
	}
	// What a restart left uncommitted, except images no page uses yet.
	r.Lock.Lock()
	err := r.commit(changes, force)
	r.Lock.Unlock()
	if err != nil {
		return err
	}
	for try := 0; ; try++ {
		if _, err := r.git("fetch", "-q", "origin", "+refs/heads/"+r.Branch+":refs/remotes/"+remote); err != nil {
			return err
		}
		r.Lock.Lock()
		err := r.rebase(remote)
		r.Lock.Unlock()
		if err != nil {
			return err
		}
		ahead, err := r.git("rev-list", "--count", remote+"..HEAD")
		if err != nil {
			return err
		}
		if strings.TrimSpace(ahead) == "0" {
			break
		}
		if _, err = r.git("push", "-q", "origin", "HEAD:refs/heads/"+r.Branch); err == nil {
			break
		} else if try >= 3 {
			return err
		}
		// Someone pushed in between: fetch and rebase again.
	}
	out, err := r.git("log", "-1", "--format=%H %cI")
	if err != nil {
		return err
	}
	f := strings.Fields(out)
	at, _ := time.Parse(time.RFC3339, f[1])
	r.mu.Lock()
	r.st.Commit, r.st.CommitAt = f[0], at
	r.ready = true
	r.mu.Unlock()
	return nil
}

// open clones the repository, or repairs what an interrupted run left.
func (r *Repo) open() error {
	gitDir := filepath.Join(r.Dir, ".git")
	if !fileExists(gitDir) {
		if l, err := os.ReadDir(r.Dir); err == nil && len(l) > 0 {
			return fmt.Errorf("%s is not empty and is not a git clone", r.Dir)
		}
		tmp := r.Dir + ".clone"
		if err := os.RemoveAll(tmp); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(r.Dir), 0o755); err != nil {
			return err
		}
		if _, err := r.gitIn(filepath.Dir(r.Dir), "clone", "-q", "--depth", "1", "--branch", r.Branch, r.URL, tmp); err != nil {
			return err
		}
		_ = os.Remove(r.Dir) // an empty folder
		return os.Rename(tmp, r.Dir)
	}
	// This process is the clone's only user: locks are leftovers.
	_ = filepath.WalkDir(gitDir, func(p string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() && strings.HasSuffix(p, ".lock") {
			_ = os.Remove(p)
		}
		return nil
	})
	if r.rebasing() {
		if _, err := r.git("rebase", "--abort"); err != nil {
			return err
		}
	}
	_, err := r.git("remote", "set-url", "origin", r.URL)
	return err
}

func (r *Repo) rebasing() bool {
	return fileExists(filepath.Join(r.Dir, ".git", "rebase-merge")) || fileExists(filepath.Join(r.Dir, ".git", "rebase-apply"))
}

func (r *Repo) commit(changes []string, force string) error {
	var paths []string
	for _, p := range []string{"content", "data", "static", "shop.yaml"} {
		if fileExists(filepath.Join(r.Dir, p)) {
			paths = append(paths, p)
		}
	}
	out, err := r.git(append([]string{"status", "--porcelain", "--"}, paths...)...)
	if err != nil {
		return err
	}
	dirty := false
	for _, l := range strings.Split(out, "\n") {
		if len(l) > 3 && !strings.HasPrefix(strings.Trim(l[3:], `"`), "static/") {
			dirty = true
		}
	}
	if !dirty && force == "" {
		return nil
	}
	if len(paths) > 0 {
		if _, err := r.git(append([]string{"add", "-A", "--"}, paths...)...); err != nil {
			return err
		}
	}
	msg := force
	if msg == "" {
		msg = "Shop admin: " + strings.Join(uniq(changes), "; ")
		if len(changes) == 0 {
			msg = "Shop admin: changes"
		}
	}
	if m := []rune(msg); len(m) > 400 {
		msg = string(m[:400]) + "…"
	}
	_, err = r.git("commit", "-q", "--allow-empty", "-m", msg)
	return err
}

// rebase puts the unpushed admin changes on top of what was pushed from
// elsewhere. Where both changed the same lines, the admin's version wins; the
// other one stays in the history.
func (r *Repo) rebase(onto string) error {
	_, err := r.git("rebase", "-q", "--empty=keep", "-X", "theirs", onto)
	for i := 0; err != nil && r.rebasing() && i < 50; i++ {
		// One side deleted or renamed a file the other changed.
		var out string
		if out, err = r.git("diff", "--name-only", "--diff-filter=U", "-z"); err != nil {
			break
		}
		for _, p := range strings.Split(strings.Trim(out, "\x00"), "\x00") {
			if p == "" {
				continue
			}
			if _, e := r.git("cat-file", "-e", "REBASE_HEAD:"+p); e == nil {
				_, err = r.git("checkout", "REBASE_HEAD", "--", p)
			} else {
				_, err = r.git("rm", "-q", "-f", "--", p)
			}
			if err != nil {
				break
			}
		}
		if err == nil {
			_, err = r.git("rebase", "--continue")
		}
	}
	if err != nil && r.rebasing() {
		_, _ = r.git("rebase", "--abort")
	}
	return err
}

func (r *Repo) git(args ...string) (string, error) { return r.gitIn(r.Dir, args...) }

func (r *Repo) gitIn(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "user.name=Shop admin", "-c", "user.email=shop-admin@localhost",
		"-c", "core.autocrlf=false", "-c", "core.quotepath=false", "-c", "commit.gpgsign=false", "-c", "gc.autoDetach=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "LC_ALL=C")
	if r.Key != "" {
		kh, err := r.knownHosts()
		if err != nil {
			return "", err
		}
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -i "+shellQuote(r.Key)+" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=20 -o UserKnownHostsFile="+shellQuote(kh))
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if len(msg) > 1500 {
			msg = msg[len(msg)-1500:]
		}
		if ctx.Err() != nil {
			err = errors.New("no answer after 5 minutes")
		}
		return stdout.String(), fmt.Errorf("git %s: %w: %s", args[0], err, msg)
	}
	return stdout.String(), nil
}

func (r *Repo) knownHosts() (string, error) {
	p := r.Dir + ".known_hosts"
	if b, err := os.ReadFile(p); err == nil && string(b) == githubHostKey {
		return p, nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	return p, os.WriteFile(p, []byte(githubHostKey), 0o644)
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
