package editor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// MaxUpload is the largest image accepted.
const MaxUpload = 15 << 20

var imageExt = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true, ".avif": true, ".svg": true}

// Media is an image under static/.
type Media struct {
	URL      string    `json:"url"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

func (s *Site) mediaDir() string {
	d := strings.Trim(s.MediaDir, "/")
	if d == "" {
		d = "images/shop"
	}
	return d
}

// Upload stores an image under static/<MediaDir>/ and returns its URL.
func (s *Site) Upload(name string, r io.Reader) (Media, error) {
	ext := strings.ToLower(path.Ext(name))
	if ext == ".jpe" {
		ext = ".jpg"
	}
	if !imageExt[ext] {
		return Media{}, fmt.Errorf("%s: only jpg, png, webp, gif, avif and svg images", name)
	}
	b, err := io.ReadAll(io.LimitReader(r, MaxUpload+1))
	if err != nil {
		return Media{}, err
	}
	if len(b) > MaxUpload {
		return Media{}, fmt.Errorf("%s is larger than %d MB", name, MaxUpload>>20)
	}
	if ext == ".svg" && bytes.Contains(bytes.ToLower(b), []byte("<script")) {
		return Media{}, errors.New("SVG files with scripts are refused")
	}
	base := Slugify(strings.TrimSuffix(path.Base(name), path.Ext(name)))
	if base == "" {
		base = "image"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Join(s.Dir, "static", filepath.FromSlash(s.mediaDir()))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Media{}, err
	}
	file := base + ext
	for i := 2; fileExists(filepath.Join(dir, file)); i++ {
		file = fmt.Sprintf("%s-%d%s", base, i, ext)
	}
	if err := os.WriteFile(filepath.Join(dir, file), b, 0o644); err != nil {
		return Media{}, err
	}
	return Media{URL: "/" + s.mediaDir() + "/" + file, Size: int64(len(b)), Modified: time.Now()}, nil
}

// MediaList lists uploaded images, newest first.
func (s *Site) MediaList() ([]Media, error) {
	root := filepath.Join(s.Dir, "static", filepath.FromSlash(s.mediaDir()))
	out := []Media{}
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return filepath.SkipDir
			}
			return err
		}
		if e.IsDir() || !imageExt[strings.ToLower(filepath.Ext(p))] {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(filepath.Join(s.Dir, "static"), p)
		out = append(out, Media{URL: "/" + filepath.ToSlash(rel), Size: info.Size(), Modified: info.ModTime()})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Modified.After(out[j].Modified) })
	return out, err
}

// Builder runs the site build after changes, one at a time; changes made
// while a build runs trigger one more build.
type Builder struct {
	Dir     string
	Cmd     []string      // e.g. hugo --gc --minify
	Timeout time.Duration // default 5 minutes
	After   func() error  // e.g. reload the catalog
	Commit  bool          // git commit content, data and static after a build
	Log     func(format string, v ...any)

	mu      sync.Mutex
	timer   *time.Timer
	running bool
	again   bool
	st      BuildStatus
}

// BuildStatus is shown in the admin panel.
type BuildStatus struct {
	Enabled  bool      `json:"enabled"`
	Command  string    `json:"command"`
	Running  bool      `json:"running"`
	Pending  bool      `json:"pending"`
	Started  time.Time `json:"started,omitempty"`
	Finished time.Time `json:"finished,omitempty"`
	OK       bool      `json:"ok"`
	Error    string    `json:"error,omitempty"`
	Output   string    `json:"output,omitempty"`
	Changes  []string  `json:"changes,omitempty"` // what is waiting for the next build

	// Publishing through git (see Repo): Mode is "git".
	Mode       string    `json:"mode,omitempty"`
	Ready      bool      `json:"ready"`                 // the source is there
	Commit     string    `json:"commit,omitempty"`      // last published commit
	CommitAt   time.Time `json:"commit_at,omitempty"`   // when it was made
	Tracked    bool      `json:"tracked,omitempty"`     // Live is known
	Live       bool      `json:"live,omitempty"`        // the site serves it
	ActionsURL string    `json:"actions_url,omitempty"` // the deploy's log
}

// Status returns the last build.
func (b *Builder) Status() BuildStatus {
	if b == nil {
		return BuildStatus{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.st
	st.Enabled, st.Ready = len(b.Cmd) > 0, true
	st.Command = strings.Join(b.Cmd, " ")
	st.Running = b.running
	st.Pending = b.timer != nil || b.again
	st.Changes = append([]string{}, b.st.Changes...)
	return st
}

// Changed records a change and schedules a build a moment later.
func (b *Builder) Changed(what string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.st.Changes = append(b.st.Changes, what)
	if len(b.Cmd) == 0 {
		return
	}
	if b.timer != nil {
		b.timer.Stop()
	}
	b.timer = time.AfterFunc(1500*time.Millisecond, func() {
		b.mu.Lock()
		b.timer = nil
		b.mu.Unlock()
		b.Run()
	})
}

// Note records a change like Changed.
func (b *Builder) Note(what string) { b.Changed(what) }

// Run builds now (or once more after the running build).
func (b *Builder) Run() {
	if b == nil || len(b.Cmd) == 0 {
		return
	}
	b.mu.Lock()
	if b.running {
		b.again = true
		b.mu.Unlock()
		return
	}
	b.running = true
	changes := b.st.Changes
	b.st.Changes = nil
	b.st.Started = time.Now()
	b.mu.Unlock()

	out, err := b.run(b.Cmd...)
	if err == nil && b.After != nil {
		err = b.After()
	}
	if err == nil && b.Commit && len(changes) > 0 {
		b.commit(changes)
	}

	b.mu.Lock()
	b.running = false
	b.st.Finished = time.Now()
	b.st.OK = err == nil
	b.st.Error = ""
	if err != nil {
		b.st.Error = err.Error()
		b.st.Changes = append(changes, b.st.Changes...)
	}
	if len(out) > 8000 {
		out = "…" + out[len(out)-8000:]
	}
	b.st.Output = out
	again := b.again
	b.again = false
	b.mu.Unlock()
	if err != nil && b.Log != nil {
		b.Log("editor: build failed: %v\n%s", err, out)
	}
	if again {
		go b.Run()
	}
}

func (b *Builder) run(args ...string) (string, error) {
	t := b.Timeout
	if t == 0 {
		t = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), t)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = b.Dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (b *Builder) commit(changes []string) {
	if _, err := b.run("git", "add", "-A", "--", "content", "data", "static", "shop.yaml"); err != nil {
		// shop.yaml may not exist at the root: retry without it.
		_, _ = b.run("git", "add", "-A", "--", "content", "data", "static")
	}
	msg := "Shop admin: " + strings.Join(uniq(changes), "; ")
	if len(msg) > 400 {
		msg = msg[:400] + "…"
	}
	if out, err := b.run("git", "-c", "user.name=Shop admin", "-c", "user.email=shop-admin@localhost", "commit", "-q", "-m", msg); err != nil && b.Log != nil && !strings.Contains(out, "nothing to commit") {
		b.Log("editor: git commit: %v %s", err, out)
	}
}

func uniq(l []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range l {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
