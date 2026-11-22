package pimodel

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SatoriTours/kaiwu/server/internal/pirpc"
)

func TestTitleSummaryUsesToollessRPCAndCleansUp(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "unrelated-test-secret")
	program := filepath.Join(t.TempDir(), "fakepi")
	if out, err := exec.Command("go", "build", "-o", program, "../agent/testdata/fakepi").CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	c := &Catalog{Program: program, SourceDir: t.TempDir(), DataDir: t.TempDir()}
	title, err := c.SummarizeTitle(context.Background(), "界面保持原样。核心需求是把每段聊天保存进数据库，重启后恢复。", "fixture", "isolated-test", "", "server_pi")
	if err != nil || title != "聊天记录持久化与恢复" {
		t.Fatalf("%q %v", title, err)
	}
	entries, _ := os.ReadDir(c.DataDir)
	if len(entries) != 0 {
		t.Fatal("temporary credentials left behind")
	}

	// A task without server_pi authorization must not even read the source.
	if err = os.WriteFile(filepath.Join(c.SourceDir, "auth.json"), []byte("invalid private source"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = c.SummarizeTitle(context.Background(), "核心需求是保存聊天", "fixture", "isolated-test", "", ""); err != nil {
		t.Fatal("unauthorized source was loaded", err)
	}
	if _, err = c.SummarizeTitle(context.Background(), "核心需求是保存聊天", "fixture", "isolated-test", "", "server_pi"); err == nil {
		t.Fatal("invalid authorized source accepted")
	}
	if _, err = c.SummarizeTitle(context.Background(), "hello", "", "", "", ""); err == nil {
		t.Fatal("missing model accepted")
	}
}

func TestTitleValidationRejectsInstructionsAndMultiline(t *testing.T) {
	for _, v := range []string{"", "一行\n另一行", "<script>", "标题：" + string(make([]rune, 40))} {
		if _, err := validateTitle(v); err == nil {
			t.Fatalf("accepted %q", v)
		}
	}
	if v, e := validateTitle("「聊天记录持久化」"); e != nil || v != "聊天记录持久化" {
		t.Fatal(v, e)
	}
}

func TestTitleStreamFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"deadline", context.DeadlineExceeded, "标题总结超时"},
		{"wrapped deadline", fmt.Errorf("read: %w", context.DeadlineExceeded), "标题总结超时"},
		{"canceled", context.Canceled, "标题总结已取消"},
		{"wrapped cancel", fmt.Errorf("read: %w", context.Canceled), "标题总结已取消"},
		{"helper exit", pirpc.ErrProcessExit, "标题进程已退出"},
		{"stream closed", io.EOF, "标题流提前结束"},
		{"protocol", pirpc.ErrProtocol, "标题流中断"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := titleStreamFailure(tc.err)
			if got == nil || got.Error() != tc.want {
				t.Fatalf("classification = %v, want %q", got, tc.want)
			}
		})
	}
	// Provider text and credentials never reach the reported classification.
	raw := fmt.Errorf("provider rejected: 401 invalid api key sk-live-SECRET")
	if got := titleStreamFailure(raw); strings.Contains(got.Error(), "sk-live") || strings.Contains(got.Error(), "401") {
		t.Fatalf("leaked provider detail: %v", got)
	}
}

func TestTitleReportsHelperExitWithoutLeakingDetail(t *testing.T) {
	program := filepath.Join(t.TempDir(), "fakepi")
	if out, err := exec.Command("go", "build", "-o", program, "../agent/testdata/fakepi").CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	c := &Catalog{Program: program, SourceDir: t.TempDir(), DataDir: t.TempDir()}
	_, err := c.SummarizeTitle(context.Background(), "__TITLE_EXIT__ 核心需求是保存聊天", "fixture", "isolated-test", "", "server_pi")
	if err == nil || err.Error() != "标题进程已退出" {
		t.Fatalf("error = %v, want helper exit classification", err)
	}
	entries, _ := os.ReadDir(c.DataDir)
	if len(entries) != 0 {
		t.Fatal("temporary title directory left behind")
	}
}
