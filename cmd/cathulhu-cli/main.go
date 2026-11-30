package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/sakiko999/cathulhu/internal/platform/ipc"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	sub := os.Args[1]
	args := os.Args[2:]

	var err error
	switch sub {
	case "spawn":
		err = cmdSpawn(args)
	case "send":
		err = cmdSend(args)
	case "ask":
		err = cmdAsk(args)
	case "reply":
		err = cmdReply(args)
	case "done":
		err = cmdDone(args)
	case "status":
		err = cmdStatus(args)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "cathulhu-cli %s: %v\n", sub, err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `Cathulhu ultra-thin orchestration CLI:
  cathulhu-cli spawn  --tier <smart|flash> [--worktree shared|isolated] [--name <slug>] --spec "<task>"
  cathulhu-cli send   --to <session_id> [--kind message|status] --body "<text>"
  cathulhu-cli ask    --body "<question>"
  cathulhu-cli reply  --id <mail_id> --body "<answer>"
  cathulhu-cli done   [--outcome succeeded|failed] --summary "<result>"
  cathulhu-cli status`)
}

func cmdSpawn(args []string) error {
	fs := flag.NewFlagSet("spawn", flag.ExitOnError)
	tier := fs.String("tier", "flash", "helper tier: smart or flash")
	wt := fs.String("worktree", "isolated", "workspace mode: shared or isolated")
	name := fs.String("name", "", "optional short name / branch slug")
	spec := fs.String("spec", "", "self-contained task specification")
	_ = fs.Parse(args)
	return callIPC("/v1/spawn", map[string]any{
		"tier":     *tier,
		"worktree": *wt,
		"name":     *name,
		"spec":     *spec,
	})
}

func cmdSend(args []string) error {
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	to := fs.String("to", "", "recipient session id")
	kind := fs.String("kind", "message", "message or status")
	body := fs.String("body", "", "message body")
	op := fs.String("op", "", "optional idempotency operation id")
	_ = fs.Parse(args)
	return callIPC("/v1/send", map[string]any{
		"to":           *to,
		"kind":         *kind,
		"body":         *body,
		"operation_id": *op,
	})
}

func cmdAsk(args []string) error {
	fs := flag.NewFlagSet("ask", flag.ExitOnError)
	body := fs.String("body", "", "question for coordinator")
	op := fs.String("op", "", "optional idempotency operation id")
	_ = fs.Parse(args)
	return callIPC("/v1/ask", map[string]any{
		"body":         *body,
		"operation_id": *op,
	})
}

func cmdReply(args []string) error {
	fs := flag.NewFlagSet("reply", flag.ExitOnError)
	mailID := fs.String("id", "", "question mail id")
	body := fs.String("body", "", "reply body")
	op := fs.String("op", "", "optional idempotency operation id")
	_ = fs.Parse(args)
	return callIPC("/v1/reply", map[string]any{
		"mail_id":      *mailID,
		"body":         *body,
		"operation_id": *op,
	})
}

func cmdDone(args []string) error {
	fs := flag.NewFlagSet("done", flag.ExitOnError)
	outcome := fs.String("outcome", "succeeded", "succeeded or failed")
	summary := fs.String("summary", "", "concise task summary")
	op := fs.String("op", "", "optional idempotency operation id")
	_ = fs.Parse(args)
	return callIPC("/v1/done", map[string]any{
		"outcome":      *outcome,
		"summary":      *summary,
		"operation_id": *op,
	})
}

func cmdStatus(_ []string) error {
	return callIPC("/v1/status", map[string]any{})
}

func callIPC(path string, payload any) error {
	addr := os.Getenv("CATHULHU_IPC_ADDR")
	if addr == "" {
		addr = ipc.DefaultAddress("default")
	}
	sessID := os.Getenv("CATHULHU_SESSION_ID")
	if sessID == "" {
		return fmt.Errorf("CATHULHU_SESSION_ID is not set (must be invoked from a Cathulhu-managed agent session)")
	}

	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	client := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return ipc.Dial(ctx, addr)
			},
		},
	}

	req, err := http.NewRequest(http.MethodPost, "http://cathulhu.local"+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Cathulhu-Session-ID", sessID)

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(out))
	}
	fmt.Println(string(out))
	return nil
}
