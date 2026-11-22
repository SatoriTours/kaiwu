package gitops

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SatoriTours/kaiwu/server/internal/githubauth"
)

// loopbackResolver is the production HTTPS resolver with only the frozen remote
// host replaced for an offline loopback server. It is a test-only injection: the
// production canonical host check stays github.com.
func loopbackResolver(t *testing.T, host, token string) *githubauth.Resolver {
	t.Helper()
	bin := realServerBinary(t)
	r, e := githubauth.New(githubauth.Config{Lookup: func(k string) (string, bool) {
		if k == "KAIWU_GITHUB_GIT_TOKEN" {
			return token, true
		}
		return "", false
	}, Executable: func() (string, error) { return bin, nil }, CanonicalHost: host})
	if e != nil {
		t.Fatal(e)
	}
	return r
}

// real401 runs a real git clone against a loopback HTTPS server that answers 401
// once. Git performs its genuine credential handshake, including the
// capability[]/wwwauth[] arrays, through the controlled helper.
func real401(t *testing.T, token string, withBridge bool) (authOK bool, gitOut string, gitErr error) {
	t.Helper()
	var authenticated atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); ok && u == "x-access-token" && p == token {
			authenticated.Store(true)
			// Serve a valid empty upload-pack advertisement so git can finish the
			// whole authenticated flow, including its trailing helper store call.
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			_, _ = w.Write([]byte("001e# service=git-upload-pack\n00000000"))
			return
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="probe"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	dir := t.TempDir()
	host := strings.TrimPrefix(server.URL, "https://")
	g(t, dir, "init", "--template=")
	url := server.URL + "/o/r.git"
	var config []string
	var env []string
	var credential *githubauth.GitCredential
	if withBridge {
		cred, e := loopbackResolver(t, host, token).Git(context.Background(), githubauth.RefHTTPS, "https://"+host+"/o/r.git")
		if e != nil {
			t.Fatalf("resolve: %v", e)
		}
		defer func() { _ = cred.Close() }()
		config, env, credential = cred.Config, cred.Env, &cred
	} else {
		// Allow the self-signed loopback certificate only; no credential config.
		env = append(env, "GIT_SSL_NO_VERIFY=1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", bridgeArgs(dir, config, "clone", "--no-checkout", url, filepath.Join(dir, "clone"))...)
	cmd.Env = append(append(Env(), env...), "GIT_SSL_NO_VERIFY=1")
	start := cmd.Start
	if credential != nil {
		start = func() error { return credential.Start(cmd) }
	}
	out, e := runCredentialTest(cmd, start)
	return authenticated.Load(), out, e
}

// C1: git really sends legitimate repeated array fields on a 401. Rejecting them
// as "duplicate" breaks the first authentication of any private repository.
func TestCredentialBridgeAcceptsGit401Arrays(t *testing.T) {
	token := "fake-token-not-a-real-credential"

	ok, out, err := real401(t, token, true)
	if !ok || strings.Contains(out, token) {
		t.Fatalf("C1 FINDING: real 401 handshake did not authenticate (auth=%v): %s", ok, out)
	}
	if err != nil {
		t.Fatalf("C1 FINDING: authenticated flow did not finish cleanly: %v %s", err, out)
	}
}

// Git normalizes url= into protocol/host and strips path by default. The
// real helper rejects conflicts that survive as a disallowed effective target;
// raw mixing that Git erased is tested directly at the helper boundary.
func TestCredentialBridgeRejectsMixedHostFields(t *testing.T) {
	const token = "fake-token-not-a-real-credential"
	for _, tc := range []struct{ name, stdin string }{
		{"host", "url=https://github.com/o/r.git\nhost=example.invalid\n\n"},
		{"scheme", "url=https://github.com/o/r.git\nprotocol=http\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cred := bridgeCredential(t, token)
			defer cred.Close()
			out, err := fill(t, t.TempDir(), cred, tc.stdin)
			if err == nil || strings.Contains(out, "password=") {
				t.Fatalf("Git accepted a disallowed effective target: %v", err)
			}
		})
	}
}

func TestCredentialBridgeGitNormalizesApprovedTarget(t *testing.T) {
	const token = "fake-token-not-a-real-credential"
	for _, tc := range []struct{ name, stdin string }{
		{"path omitted by Git", "url=https://github.com/o/r.git\npath=other/repo.git\n\n"},
		{"URL parsed by Git", "protocol=https\nhost=github.com\nurl=https://github.com/o/r.git\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cred := bridgeCredential(t, token)
			defer cred.Close()
			out, err := fill(t, t.TempDir(), cred, tc.stdin)
			if err != nil || !strings.Contains(out, "password="+token) {
				t.Fatalf("Git did not produce the approved host/scheme request: %v", err)
			}
		})
	}
}

// A second Git process must not be launched with the same credential, even
// while the object is open. The helper's pipe is independently single-use.
func TestCredentialBridgeSecondGetFailsClosed(t *testing.T) {
	const token = "fake-token-not-a-real-credential"
	cred := bridgeCredential(t, token)
	defer cred.Close()
	dir := t.TempDir()
	input := "protocol=https\nhost=github.com\n\n"
	if out, err := fill(t, dir, cred, input); err != nil || !strings.Contains(out, "password="+token) {
		t.Fatalf("first Git start did not receive the fixture credential: %v", err)
	}
	if out, err := fill(t, dir, cred, input); err == nil || out != "" {
		t.Fatalf("second start was not refused before Git launch: %v", err)
	}
}

// A real Git approve/reject must not read or write a credential via the
// helper's store/erase paths.
func TestCredentialBridgeStoreAndEraseAreNoOps(t *testing.T) {
	const token = "fake-token-not-a-real-credential"
	for _, op := range []string{"approve", "reject"} {
		t.Run(op, func(t *testing.T) {
			cred := bridgeCredential(t, token)
			defer cred.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "git", bridgeArgs(t.TempDir(), cred.Config, "credential", op)...)
			cmd.Env = append(Env(), cred.Env...)
			cmd.Stdin = strings.NewReader("protocol=https\nhost=github.com\nusername=x-access-token\npassword=" + token + "\n\n")
			out, err := runCredentialTest(cmd, func() error { return cred.Start(cmd) })
			if err != nil || out != "" {
				t.Fatalf("%s was not a silent no-op: %v", op, err)
			}
		})
	}
}
