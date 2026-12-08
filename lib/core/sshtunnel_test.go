//go:build darwin || freebsd || linux || netbsd || openbsd

package core

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/enr/go-files/files"
)

func knownHostsFileForTest(t *testing.T, hostPattern, pubKeyPath string) string {
	t.Helper()
	keyLine := pubKeyKnownHostsLine(t, pubKeyPath)
	return writeKnownHostsFile(t, hostPattern, keyLine)
}

func TestSSHTunnelHappyPath(t *testing.T) {

	useTestLogger(t, LoggerConfig{
		Debug: true,
		Color: false,
	})

	sshUser := `test`
	sshSecret := `test`
	sshKeyName := `runp`

	var err error
	sshKey, err := filepath.Abs(fmt.Sprintf(`../../testdata/keys/%s`, sshKeyName))
	if err != nil {
		t.Fatal(err)
	}
	if !files.Exists(sshKey) {
		t.Fatalf(`SSH key not found: %s`, sshKey)
	}

	// Free ports chosen at run time: fixed ports collide with other
	// processes on shared CI machines.
	local := Endpoint{
		Port: freeTCPPort(t),
	}
	jump := Endpoint{
		Host: "localhost",
		Port: freeTCPPort(t),
	}
	target := Endpoint{
		Host: "localhost",
		Port: freeTCPPort(t),
	}

	jumpListener, _, _ := testListener(jump, t)
	defer jumpListener.Close()

	sshConfig, err := sshServerConfig(sshUser, sshSecret, sshKey)
	if err != nil {
		t.Fatal(err)
	}

	startSSHServer(jumpListener, sshConfig, t)

	stubResponse := `test-test`
	https := httpServer(target, stubResponse, t)
	defer https.Close()

	knownHostsFile := knownHostsFileForTest(t,
		fmt.Sprintf("[%s]:%d", jump.Host, jump.Port),
		"../../testdata/keys/runp.pub",
	)

	tunnel := &SSHTunnelProcess{
		User: sshUser,
		Auth: Auth{
			Secret: sshSecret,
		},
		Local:          local,
		Jump:           jump,
		Target:         target,
		KnownHostsFile: knownHostsFile,
	}

	cmd, err := tunnel.StartCommand()
	if err != nil {
		t.Fatalf("Unexpected error %v", err)
	}

	r, w, _ := os.Pipe()
	defer func() {

		w.Close()
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			t.Log(string(scanner.Bytes()))
		}
		if err := scanner.Err(); err != nil {
			t.Logf("Error in reading output: %s", err)
		}
	}()
	cmd.Stdout(w)
	cmd.Stderr(w)

	err = cmd.Start()
	if err != nil {
		t.Fatalf("Unexpected error %v", err)
	}
	// Wait's result is checked by the test goroutine: calling t.Errorf from
	// a goroutine that outlives the test panics.
	waitErr := make(chan error, 1)
	go func() { waitErr <- cmd.Wait() }()
	defer func() {
		cmd.Stop()
		select {
		case err := <-waitErr:
			if err != nil {
				t.Errorf("Unexpected error from Wait: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("tunnel did not stop")
		}
	}()

	var testClient = &http.Client{
		Timeout: time.Second * 2,
	}

	// Wait listens in the background: wait for the local port to accept.
	waitDeadline := time.Now().Add(2 * time.Second)
	for {
		c, dialErr := net.Dial("tcp", local.String())
		if dialErr == nil {
			c.Close()
			break
		}
		if time.Now().After(waitDeadline) {
			t.Fatalf("tunnel not listening on %s: %v", local.String(), dialErr)
		}
		time.Sleep(20 * time.Millisecond)
	}

	testURL := fmt.Sprintf(`http://%s`, local.String())
	resp, err := testClient.Get(testURL)
	if err != nil {
		t.Fatalf("Error calling local %s: %v", testURL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("Error reading response from %s: %v", testURL, err)
	}
	if b := strings.TrimSpace(string(body)); b != stubResponse {
		t.Errorf("Response from local, expected: <%s> got <%s>", stubResponse, b)
	}
}
