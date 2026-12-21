package editor

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=PC", "-c", "user.email=pc@localhost", "-c", "core.autocrlf=false", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// repoSite is a bare "GitHub" repository with the test site, a PC clone and
// the server's editor.
func repoSite(t *testing.T) (origin, pc string, s *Site, r *Repo) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	pc = site(t).Dir
	origin = filepath.Join(t.TempDir(), "origin.git")
	gitT(t, pc, "init", "-q", "-b", "main")
	gitT(t, pc, "add", "-A")
	gitT(t, pc, "commit", "-q", "-m", "site")
	gitT(t, pc, "clone", "-q", "--bare", pc, origin)
	gitT(t, pc, "remote", "add", "origin", origin)
	s, r = server(t, origin, filepath.Join(t.TempDir(), "source"))
	if err := r.publish(""); err != nil {
		t.Fatal(err)
	}
	return
}

func server(t *testing.T, origin, dir string) (*Site, *Repo) {
	s := &Site{Dir: dir, Languages: []string{"en", "fr"}, TrashDir: t.TempDir()}
	return s, &Repo{URL: "file://" + filepath.ToSlash(origin), Branch: "main", Dir: dir, Lock: s.Locker(), Delay: 10 * time.Millisecond,
		DeployedFile: filepath.Join(t.TempDir(), "deployed-sha"), Log: t.Logf}
}

func newProduct(t *testing.T, s *Site, sku string) *Product {
	t.Helper()
	p, err := s.Save("", &Product{SKU: sku, Price: 40, Langs: map[string]*Translation{"en": {Title: sku}}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRepoPublish(t *testing.T) {
	t.Parallel()
	origin, pc, s, r := repoSite(t)
	if !r.Ready() || r.Status().Commit != gitT(t, pc, "rev-parse", "HEAD") {
		t.Fatalf("status after clone: %+v", r.Status())
	}
	head := func() string { return gitT(t, origin, "rev-parse", "main") }

	// An image alone waits for the product that shows it.
	before := head()
	if _, err := s.Upload("lamp.jpg", strings.NewReader("jpeg")); err != nil {
		t.Fatal(err)
	}
	r.Note("upload")
	if err := r.publish(""); err != nil || head() != before {
		t.Fatalf("image pushed alone: %v", err)
	}
	// Meanwhile the PC pushes something else.
	write(t, pc, "content/en/about.md", "---\ntitle: About\n---\n")
	gitT(t, pc, "add", "-A")
	gitT(t, pc, "commit", "-q", "-m", "about")
	gitT(t, pc, "push", "-q", "origin", "main")

	newProduct(t, s, "lamp")
	r.Changed("add product lamp (admin)")
	for i := 0; i < 500 && (r.Status().Pending || r.Status().Running || head() == before || r.Status().Commit != head()); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	files := gitT(t, origin, "ls-tree", "-r", "--name-only", "main")
	for _, f := range []string{"content/en/products/lamp.md", "static/images/shop/lamp.jpg", "content/en/about.md"} {
		if !strings.Contains(files, f) {
			t.Errorf("%s was not pushed:\n%s", f, files)
		}
	}
	if m := gitT(t, origin, "log", "-1", "--format=%s", "main"); m != "Shop admin: add product lamp (admin)" {
		t.Errorf("message %q", m)
	}
	if !fileExists(filepath.Join(s.Dir, "content/en/about.md")) {
		t.Error("the PC's page did not reach the server")
	}

	// Live once the deploy of this commit, or of a later one, is done.
	st := r.Status()
	if !st.OK || st.Tracked || st.Commit != head() {
		t.Fatalf("status: %+v", st)
	}
	os.WriteFile(r.DeployedFile, []byte(before+"\n"), 0o644)
	if st = r.Status(); !st.Tracked || st.Live {
		t.Fatalf("live too early: %+v", st)
	}
	os.WriteFile(r.DeployedFile, []byte(st.Commit+"\n"), 0o644)
	if st = r.Status(); !st.Live {
		t.Fatalf("not live: %+v", st)
	}
}

func TestRepoConflicts(t *testing.T) {
	t.Parallel()
	origin, pc, s, r := repoSite(t)
	edit := func(rel, from, to string) {
		write(t, pc, rel, strings.Replace(read(t, pc, rel), from, to, 1))
	}
	push := func() {
		gitT(t, pc, "add", "-A")
		gitT(t, pc, "commit", "-q", "-m", "pc")
		gitT(t, pc, "push", "-q", "origin", "main")
	}
	// Both change the price; the PC also changes another line.
	edit("content/en/products/vase.md", "price: 25", "price: 26")
	edit("content/en/products/vase.md", "A vase.", "A blue vase.")
	push()
	p, err := s.Product("product-vase")
	if err != nil {
		t.Fatal(err)
	}
	p.Price = 30
	if _, err := s.Save(p.Key, p); err != nil {
		t.Fatal(err)
	}
	if err := r.publish(""); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, origin, "show", "main:content/en/products/vase.md"); !strings.Contains(got, "price: 30") || !strings.Contains(got, "A blue vase.") {
		t.Errorf("merged page:\n%s", got)
	}
	// The PC edits a product that the admin deletes.
	gitT(t, pc, "pull", "-q", "origin", "main")
	edit("content/en/products/vase.md", "A blue vase.", "A green vase.")
	push()
	if err := s.Delete("product-vase"); err != nil {
		t.Fatal(err)
	}
	if err := r.publish(""); err != nil {
		t.Fatal(err)
	}
	if files := gitT(t, origin, "ls-tree", "-r", "--name-only", "main"); strings.Contains(files, "vase.md") {
		t.Errorf("deleted product still there:\n%s", files)
	}
	if r.rebasing() {
		t.Error("rebase left open")
	}
}

func TestRepoRestart(t *testing.T) {
	t.Parallel()
	origin, _, s, r := repoSite(t)
	// The server stops after a save, before the push, in the middle of git.
	newProduct(t, s, "lamp")
	write(t, s.Dir, ".git/index.lock", "")
	_, r2 := server(t, origin, s.Dir)
	if err := r2.publish(""); err != nil {
		t.Fatal(err)
	}
	if files := gitT(t, origin, "ls-tree", "-r", "--name-only", "main"); !strings.Contains(files, "products/lamp.md") {
		t.Errorf("product lost:\n%s", files)
	}
	// GitHub unreachable: the change is kept, then sent.
	newProduct(t, s, "chair")
	moved := origin + ".away"
	if err := os.Rename(origin, moved); err != nil {
		t.Fatal(err)
	}
	if err := r2.publish(""); err == nil || r2.Status().Error == "" {
		t.Fatal("no error without the repository")
	}
	if err := os.Rename(moved, origin); err != nil {
		t.Fatal(err)
	}
	if err := r2.publish(""); err != nil || r2.Status().Error != "" {
		t.Fatalf("retry: %v %+v", err, r2.Status())
	}
	if files := gitT(t, origin, "ls-tree", "-r", "--name-only", "main"); !strings.Contains(files, "products/chair.md") {
		t.Errorf("chair lost:\n%s", files)
	}
	// A scheduled post is due: a new build without any change.
	before := gitT(t, origin, "rev-parse", "main")
	if err := r.Publish("Blog: scheduled post"); err != nil || gitT(t, origin, "rev-parse", "main") == before {
		t.Fatalf("forced publish: %v", err)
	}
}
