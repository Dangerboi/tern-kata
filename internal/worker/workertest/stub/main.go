// Command stub is a fake omp for the worker's tests. It accepts omp's headless flags, prints omp-style JSON lines
// and exits with a chosen status or hangs. Its own flags (all start with --stub-) say what to do:
//
//	--stub-exit N          exit status (default 0)
//	--stub-text T          the final assistant message (default "done")
//	--stub-text-bytes N    repeat the final message until it is at least N bytes (a message too long for an argument)
//	--stub-stop REASON     stopReason of that message (default "stop")
//	--stub-no-end          print no agent_end
//	--stub-hang            print the session line, then wait for a signal
//	--stub-log FILE        append one JSON line describing this launch
//	--stub-hang-first      like --stub-hang, but only when not started with --resume (so a resumed attempt finishes)
//	--stub-wait-for FILE   after the final assistant message, wait until FILE exists before ending the turn (a run that has said something and runs on until the test releases it)
//	--stub-linger          after agent_end, keep running until signalled (the process ended its turn but has not exited)
//	--stub-linger-first    like --stub-linger, but only when not started with --resume (so a resumed attempt exits)
//	--stub-fail-when T     exit 1 when the prompt contains T
//	--stub-fail-once-when T  like --stub-fail-when, but not on a retry (a prompt with a "# Retry" section)
//	--stub-hang-when T     like --stub-hang-first for a prompt that contains T: hang unless resumed
//	--stub-leave-child FILE  before exiting, start a sleeping descendant in the agent's group and write its pid to FILE
//	--stub-stderr-bytes N  before exiting, write N filler bytes then a closing line REAL-END-OF-STDERR to stderr
//	--stub-error-status N  end the turn with a provider failure: stopReason error, errorStatus N, exit 1; --stub-text, when given, ends the message
//	--stub-cost N          the turn costs N dollars: on stdout and in the session file
//	--stub-side-cost N     an advisor of the session costs N dollars, recorded only in its own transcript
//	--stub-capped          print omp's cost-gate refusal notice and exit 3
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func main() {
	var (
		exit        = 0
		text        = "done"
		stop        = "stop"
		noEnd       bool
		hang        bool
		hangFirst   bool
		linger      bool
		lingerFirst bool
		waitFor     string
		textBytes   int
		cost        float64
		sideCost    float64
		capped      bool
		errStatus   int
		stderrBytes int
		failWhen    string
		failOnce    string
		hangWhen    string
		leaveChild  string
		logPath     string
		sessionIn   string
		resume      string
		prompt      string
	)
	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--stub-exit":
			i++
			exit, _ = strconv.Atoi(args[i])
		case "--stub-text":
			i++
			text = args[i]
		case "--stub-text-bytes":
			i++
			textBytes, _ = strconv.Atoi(args[i])
		case "--stub-stop":
			i++
			stop = args[i]
		case "--stub-log":
			i++
			logPath = args[i]
		case "--stub-no-end":
			noEnd = true
		case "--stub-leave-child":
			i++
			leaveChild = args[i]
		case "--stub-hang":
			hang = true
		case "--stub-hang-first":
			hangFirst = true
		case "--stub-wait-for":
			i++
			waitFor = args[i]
		case "--stub-linger-first":
			lingerFirst = true
		case "--stub-linger":
			linger = true
		case "--stub-fail-when":
			i++
			failWhen = args[i]
		case "--stub-fail-once-when":
			i++
			failOnce = args[i]
		case "--stub-hang-when":
			i++
			hangWhen = args[i]
		case "--stub-stderr-bytes":
			i++
			stderrBytes, _ = strconv.Atoi(args[i])
		case "--stub-error-status":
			i++
			errStatus, _ = strconv.Atoi(args[i])
		case "--stub-cost":
			i++
			cost, _ = strconv.ParseFloat(args[i], 64)
		case "--stub-side-cost":
			i++
			sideCost, _ = strconv.ParseFloat(args[i], 64)
		case "--stub-capped":
			capped = true
		case "--session-dir":
			i++
			sessionIn = args[i]
		case "--resume":
			i++
			resume = args[i]
		case "--mode", "--model", "--thinking", "--approval-mode":
			i++
		default:
			if len(a) > 1 && a[0] == '@' {
				raw, _ := os.ReadFile(a[1:])
				prompt = string(raw)
			}
		}
	}
	if failWhen != "" && strings.Contains(prompt, failWhen) || failOnce != "" && strings.Contains(prompt, failOnce) && !strings.Contains(prompt, "# Retry") {
		exit = 1
	}
	if resume == "" { // the "-first" and "-when" flags act only on a fresh start, so a resumed attempt finishes
		hang = hang || hangFirst || hangWhen != "" && strings.Contains(prompt, hangWhen)
		linger = linger || lingerFirst
	}
	if logPath != "" {
		cwd, _ := os.Getwd()
		stdin := make(chan string, 1)
		go func() {
			buf := make([]byte, 1)
			n, _ := os.Stdin.Read(buf)
			if n == 0 {
				stdin <- "eof"
			} else {
				stdin <- "data"
			}
		}()
		state := "open"
		select {
		case state = <-stdin:
		case <-time.After(time.Second):
		}
		line, _ := json.Marshal(map[string]any{"args": os.Args[1:], "cwd": cwd, "author": os.Getenv("KATA_AUTHOR"), "secret": os.Getenv("STUB_SECRET"), "env_secret": os.Getenv("TK_TEST_SECRET"), "input_target": os.Getenv("KATA_INPUT_TARGET"), "daemon_dir": os.Getenv("OMP_DAEMON_DIR"), "daemon_tcp": os.Getenv("OMP_DAEMON_TCP"), "daemon_grace": os.Getenv("OMP_DAEMON_IDLE_GRACE_MS") + os.Getenv("OMP_DAEMON_RESUME_LEASE_GRACE_MS"), "prompt": prompt, "stdin": state, "resume": resume})
		if f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
	}
	if textBytes > len(text) && text != "" {
		text = strings.Repeat(text, textBytes/len(text)+1)
	}
	id := "00000000-0000-7000-8000-000000000001"
	sessionFile := ""
	header, _ := json.Marshal(map[string]any{"type": "session", "id": id})
	if sessionIn != "" {
		_ = os.MkdirAll(sessionIn, 0o755)
		if existing, _ := filepath.Glob(filepath.Join(sessionIn, "*_"+id+".jsonl")); len(existing) > 0 { // omp appends to the resumed session's file
			sessionFile = existing[0]
		} else {
			sessionFile = filepath.Join(sessionIn, fmt.Sprintf("%s_%s.jsonl", time.Now().UTC().Format("2006-01-02T15-04-05-000Z"), id))
			_ = os.WriteFile(sessionFile, append(header, '\n'), 0o644)
		}
	}
	appendTo := func(path string, line []byte) {
		if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
	}
	assistant := func(usd float64) []byte {
		line, _ := json.Marshal(map[string]any{"type": "message", "message": map[string]any{"role": "assistant", "usage": map[string]any{"cost": map[string]any{"total": usd}}}})
		return line
	}
	if sessionFile != "" && sideCost != 0 { // before a hang: a held attempt has its advisor's spend on disk
		dir := strings.TrimSuffix(sessionFile, ".jsonl")
		_ = os.MkdirAll(dir, 0o755)
		advisor := filepath.Join(dir, "__advisor.jsonl")
		if _, err := os.Stat(advisor); err != nil {
			appendTo(advisor, header)
		}
		appendTo(advisor, assistant(sideCost))
	}
	fmt.Printf(`{"type":"session","version":3,"id":%q,"timestamp":"2026-10-22T00:00:00.000Z","cwd":"/tmp"}`+"\n", id)
	fmt.Println(`{"type":"agent_start"}`)
	fmt.Println(`{"type":"surprise","unknown":true}`)
	fmt.Println("not json at all")
	if hang {
		time.Sleep(time.Hour)
	}
	if capped {
		fmt.Println(`{"type":"notice","level":"error","source":"cost-gate","message":"Cost cap reached: the next model request was not sent."}`)
		exit = 3
	}
	msg := map[string]any{
		"role": "assistant", "content": []any{map[string]any{"type": "thinking", "text": "hm"}, map[string]any{"type": "text", "text": text}},
		"provider": "stub", "model": "stub-1", "stopReason": stop,
		"usage": map[string]any{"input": 10, "output": 2, "totalTokens": 12},
	}
	if errStatus != 0 {
		errMsg := fmt.Sprintf("%d provider says no", errStatus)
		if text != "done" {
			errMsg += ": " + text
		}
		msg["content"], msg["stopReason"], msg["errorStatus"], msg["errorMessage"] = []any{}, "error", errStatus, errMsg
		exit = 1
	}
	if cost != 0 {
		msg["usage"].(map[string]any)["cost"] = map[string]any{"total": cost}
		if sessionFile != "" {
			appendTo(sessionFile, assistant(cost))
		}
	}
	message, _ := json.Marshal(msg)
	fmt.Printf(`{"type":"message_end","message":%s}`+"\n", message)
	for waitFor != "" {
		if _, err := os.Stat(waitFor); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !noEnd {
		fmt.Printf(`{"type":"agent_end","messages":[{"role":"user","content":[{"type":"text","text":"p"}]},%s],"isTerminal":true,"yielded":true}`+"\n", message)
	}
	if linger {
		time.Sleep(time.Hour)
	}
	if leaveChild != "" {
		child := exec.Command("sleep", "300")
		if err := child.Start(); err == nil {
			_ = os.WriteFile(leaveChild, []byte(strconv.Itoa(child.Process.Pid)), 0o644)
		}
	}
	if stderrBytes > 0 {
		fmt.Fprintln(os.Stderr, strings.Repeat("x", stderrBytes)+"\nREAL-END-OF-STDERR")
	}
	os.Exit(exit)
}
