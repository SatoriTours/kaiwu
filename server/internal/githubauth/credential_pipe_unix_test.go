//go:build unix

package githubauth

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCredentialPipeRejectsWrongCarrierBeforeRead(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	identity, err := credentialPipeIdentity(r)
	if err != nil {
		t.Fatal(err)
	}
	other, otherWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	defer otherWrite.Close()
	regular, err := os.OpenFile(filepath.Join(t.TempDir(), "synthetic"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer regular.Close()
	env := map[string]string{envHelperHost: "github.com", envHelperFD: "3"}
	for _, f := range []*os.File{other, w, regular} {
		called := false
		out, handled, err := credentialOutput(env, func() (io.Reader, error) {
			_, e := verifiedCredentialPipe(f, identity)
			if e != nil {
				return nil, e
			}
			called = true
			// Never read any mismatched file, even on a failing assertion.
			return strings.NewReader("fixture-should-not-be-issued\n"), nil
		}, []string{helperSubcommand, "get"}, strings.NewReader("protocol=https\nhost=github.com\n\n"))
		if err == nil || !handled || called || out != "" {
			t.Fatalf("invalid carrier was trusted: handled=%v read=%v err=%v", handled, called, err)
		}
	}
	if got, err := verifiedCredentialPipe(r, identity); err != nil || got != r {
		t.Fatalf("original read pipe rejected: %v", err)
	}
}

func TestClosedCredentialCannotStartChild(t *testing.T) {
	resolver, err := New(testConfig(envLookup(map[string]string{envGitToken: "synthetic-token"})))
	if err != nil {
		t.Fatal(err)
	}
	c, err := resolver.Git(context.Background(), RefHTTPS, "https://github.com/owner/repo.git")
	if err != nil {
		t.Fatal(err)
	}
	copyOfCred := c
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/true")
	if err := copyOfCred.Start(cmd); !errors.Is(err, errCredentialUnavailable) || cmd.Process != nil {
		t.Fatalf("closed credential allowed Start: process=%v error=%v", cmd.Process, err)
	}
}

func TestRawCredentialMixedFieldsNeverOpenCarrier(t *testing.T) {
	base := "url=https://github.com/o/r.git\n"
	for _, body := range []string{
		base + "host=example.invalid\n", base + "protocol=http\n", base + "path=other/repo.git\n",
		"protocol=https\nhost=github.com\n" + base,
	} {
		calls := 0
		out, handled, err := credentialOutput(map[string]string{envHelperHost: "github.com", envHelperFD: "3"}, func() (io.Reader, error) {
			calls++
			return strings.NewReader("synthetic-token\n"), nil
		}, []string{helperSubcommand, "get"}, strings.NewReader(body+"\n"))
		if err == nil || !handled || out != "" || calls != 0 {
			t.Fatalf("raw conflict: handled=%v carrier calls=%d err=%v", handled, calls, err)
		}
	}
}

func TestCredentialPipeSingleConsumptionAndTokenFraming(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"once", "synthetic-token\n", true},
		{"maximum", strings.Repeat("x", maxTokenBytes) + "\n", true},
		{"oversized", strings.Repeat("x", maxTokenBytes+1) + "\n", false},
		{"missing terminator", "synthetic-token", false},
		{"multiple lines", "synthetic-token\nsurplus\n", false},
		{"carriage return", "synthetic\rtoken\n", false},
		{"NUL", "synthetic\x00token\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			defer w.Close()
			identity, err := credentialPipeIdentity(r)
			if err != nil {
				t.Fatal(err)
			}
			wrote := make(chan error, 1)
			go func() {
				_, err := io.WriteString(w, tc.body)
				wrote <- errors.Join(err, w.Close())
			}()
			env := map[string]string{envHelperHost: "github.com", envHelperFD: "3"}
			run := func(op string) (string, error) {
				out, _, err := credentialOutput(env, func() (io.Reader, error) {
					return verifiedCredentialPipe(r, identity)
				}, []string{helperSubcommand, op}, strings.NewReader("protocol=https\nhost=github.com\n\n"))
				return out, err
			}
			for _, op := range []string{"store", "erase"} {
				if out, err := run(op); err != nil || out != "" {
					t.Fatalf("%s read or emitted a credential: %v", op, err)
				}
			}
			out, err := run("get")
			if writeErr := <-wrote; writeErr != nil {
				t.Fatal(writeErr)
			}
			if tc.valid {
				if err != nil || out != "username=x-access-token\npassword="+tc.body {
					t.Fatalf("valid credential rejected: %v", err)
				}
				if out, err := run("get"); err == nil || out != "" {
					t.Fatal("consumed pipe supplied another credential")
				}
			} else if err == nil || out != "" {
				t.Fatal("malformed credential frame accepted")
			}
		})
	}
}

func TestCredentialWrongAuthorityNeverOpensCarrier(t *testing.T) {
	for _, body := range []string{
		"protocol=http\nhost=github.com\n\n",
		"protocol=https\nhost=example.invalid\n\n",
		"protocol=https\nhost=github.com\nhost=github.com\n\n",
	} {
		calls := 0
		out, handled, err := credentialOutput(map[string]string{envHelperHost: "github.com", envHelperFD: "3"}, func() (io.Reader, error) {
			calls++
			return nil, errors.New("unexpected carrier access")
		}, []string{helperSubcommand, "get"}, strings.NewReader(body))
		if err == nil || !handled || out != "" || calls != 0 {
			t.Fatalf("unapproved request accessed carrier: handled=%v reads=%d err=%v", handled, calls, err)
		}
	}
}
