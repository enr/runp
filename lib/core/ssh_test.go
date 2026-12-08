//go:build darwin || freebsd || linux || netbsd || openbsd

package core

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

/*
Utility functions to test SSH connections
*/

func testListener(e Endpoint, t *testing.T) (net.Listener, string, int) {
	listener, err := net.Listen("tcp", e.String())
	if err != nil {
		t.Fatal(err)
	}

	host, portStr, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	return listener, host, port
}

func sshServerConfig(user, secret, key string) (*ssh.ServerConfig, error) {
	config := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == user && string(pass) == secret {
				return nil, nil
			}
			return nil, fmt.Errorf("password rejected for %q", c.User())
		},
	}
	keyBytes, err := os.ReadFile(key)
	if err != nil {
		return nil, err
	}
	hostKey, _ := ssh.ParsePrivateKey(keyBytes)
	config.AddHostKey(hostKey)
	return config, nil
}

// startSSHServer serves SSH on listener until it is closed, like OpenSSH
// does for what runp uses:
//   - direct-tcpip channels: the target is dialled before the channel is
//     accepted, and a failed dial rejects the channel ("connect failed");
//   - session channels: "exec" requests run the command with sh -c and
//     report its exit status.
//
// Every connection is served by goroutines of its own with no shared state,
// so concurrent connections are race free.
func startSSHServer(listener net.Listener, config *ssh.ServerConfig, t *testing.T) {
	t.Helper()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveSSHConn(conn, config)
		}
	}()
}

func serveSSHConn(conn net.Conn, config *ssh.ServerConfig) {
	sshConn, chans, reqs, err := ssh.NewServerConn(conn, config)
	if err != nil {
		conn.Close()
		return
	}
	defer sshConn.Close()
	go ssh.DiscardRequests(reqs)
	for newChannel := range chans {
		switch newChannel.ChannelType() {
		case "direct-tcpip":
			serveDirectTCPIP(newChannel)
		case "session":
			ch, requests, err := newChannel.Accept()
			if err != nil {
				continue
			}
			go serveExecSession(ch, requests)
		default:
			newChannel.Reject(ssh.UnknownChannelType, "unsupported channel type")
		}
	}
}

func serveDirectTCPIP(newChannel ssh.NewChannel) {
	var req struct {
		Host       string
		Port       uint32
		OriginHost string
		OriginPort uint32
	}
	if err := ssh.Unmarshal(newChannel.ExtraData(), &req); err != nil {
		newChannel.Reject(ssh.Prohibited, "bad request")
		return
	}
	target, err := net.Dial("tcp", net.JoinHostPort(req.Host, fmt.Sprint(req.Port)))
	if err != nil {
		newChannel.Reject(ssh.ConnectionFailed, "connect failed: "+err.Error())
		return
	}
	ch, chReqs, err := newChannel.Accept()
	if err != nil {
		target.Close()
		return
	}
	go ssh.DiscardRequests(chReqs)
	go func() {
		defer ch.Close()
		defer target.Close()
		go io.Copy(target, ch)
		io.Copy(ch, target)
	}()
}

// serveExecSession replies to "exec" before running the command, then sends
// the exit status, so that session.Run on the client gets the exit code.
func serveExecSession(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	for req := range reqs {
		switch req.Type {
		case "exec":
			var payload struct{ Command string }
			if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
				req.Reply(false, nil)
				return
			}
			req.Reply(true, nil)
			cmd := exec.Command("sh", "-c", payload.Command)
			cmd.Stdout = ch
			cmd.Stderr = ch.Stderr()
			exitCode := uint32(0)
			if err := cmd.Run(); err != nil {
				if exitErr, ok := err.(*exec.ExitError); ok {
					exitCode = uint32(exitErr.ExitCode())
				} else {
					exitCode = 1
				}
			}
			ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{exitCode}))
			return
		default:
			if req.WantReply {
				req.Reply(false, nil)
			}
		}
	}
}

// httpServer serves stubResponse on e. It listens before returning, so
// that clients never race the server start.
func httpServer(e Endpoint, stubResponse string, t *testing.T) *http.Server {
	t.Helper()
	l, err := net.Listen("tcp", e.String())
	if err != nil {
		t.Fatalf("listen %s: %v", e.String(), err)
	}
	ts := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintln(w, stubResponse)
		}),
		ReadTimeout:    2 * time.Second,
		WriteTimeout:   2 * time.Second,
		MaxHeaderBytes: 1 << 20,
	}
	go ts.Serve(l) //nolint:errcheck // returns http.ErrServerClosed on Close
	return ts
}
