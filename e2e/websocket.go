//go:build e2e

package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

const messageCount = 384

func payload(prefix string, index int) []byte {
	size := 8192
	if index == messageCount/2 {
		size = 2 << 20
	}
	head := []byte(prefix + ":" + strconv.Itoa(index) + ":")
	return append(head, bytes.Repeat([]byte{byte(index % 251)}, size-len(head))...)
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func run(binary, output string, secure, intercept bool) map[string]any {
	serverDone := make(chan error, 1)
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			serverDone <- err
			return
		}
		defer conn.Close()
		must(conn.SetReadDeadline(time.Now().Add(30 * time.Second)))
		writer := make(chan error, 1)
		go func() {
			for i := 0; i < messageCount; i++ {
				if err := conn.WriteMessage(websocket.BinaryMessage, payload("server", i)); err != nil {
					writer <- err
					return
				}
			}
			writer <- nil
		}()
		for i := 0; i < messageCount; i++ {
			_, b, err := conn.ReadMessage()
			if err != nil {
				serverDone <- err
				return
			}
			if !bytes.Equal(b, payload("client", i)) {
				serverDone <- fmt.Errorf("upstream payload mismatch %d", i)
				return
			}
		}
		if err := <-writer; err != nil {
			serverDone <- err
			return
		}
		_, _, err = conn.ReadMessage()
		if websocket.IsCloseError(err, websocket.CloseNormalClosure) {
			err = nil
		}
		serverDone <- err
	})
	var upstream *httptest.Server
	if secure {
		upstream = httptest.NewTLSServer(handler)
	} else {
		upstream = httptest.NewServer(handler)
	}
	defer upstream.Close()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(err)
	addr := l.Addr().String()
	must(l.Close())
	mode := "ws"
	if secure {
		mode = "wss-tunnel"
	}
	if intercept {
		mode = "wss-decrypted"
	}
	directory := filepath.Join(output, mode)
	must(os.MkdirAll(directory, 0700))
	logPath := filepath.Join(directory, "app.log")
	logFile, err := os.Create(logPath)
	must(err)
	defer logFile.Close()
	args := []string{"serve", "--home", filepath.Join(directory, "home"), "--addr", addr}
	if intercept {
		args = append(args, "--intercept", "127.0.0.1")
	}
	command := exec.Command(binary, args...)
	command.Env = append(os.Environ(), "HOME="+directory, "GODEBUG=x509usefallbackroots=1")
	if secure {
		root := filepath.Join(directory, "root.pem")
		must(os.WriteFile(root, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: upstream.Certificate().Raw}), 0600))
		command.Env = append(command.Env, "AICAT_E2E_ROOT="+root)
	}
	command.Stdout, command.Stderr = logFile, logFile
	must(command.Start())
	defer func() {
		_ = command.Process.Signal(syscall.SIGTERM)
		done := make(chan error, 1)
		go func() { done <- command.Wait() }()
		select {
		case err := <-done:
			must(err)
		case <-time.After(10 * time.Second):
			_ = command.Process.Kill()
			<-done
			panic("CLI did not stop")
		}
		content, err := os.ReadFile(logPath)
		must(err)
		if bytes.Contains(content, []byte("DATA RACE")) {
			panic("CLI data race")
		}
	}()
	httpClient := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: time.Second}
	defer httpClient.CloseIdleConnections()
	for deadline := time.Now().Add(10 * time.Second); ; {
		response, err := httpClient.Get("http://" + addr + "/api/traffic")
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			panic("proxy not ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	proxyURL, _ := url.Parse("http://" + addr)
	dialer := websocket.Dialer{Proxy: http.ProxyURL(proxyURL), TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, HandshakeTimeout: 5 * time.Second}
	if secure {
		dialer.TLSClientConfig.ServerName = upstream.Certificate().DNSNames[0]
	}
	endpoint := strings.Replace(upstream.URL, "http", "ws", 1) + "/ws"
	client, _, err := dialer.Dial(endpoint, nil)
	must(err)
	must(client.SetReadDeadline(time.Now().Add(30 * time.Second)))
	writer := make(chan error, 1)
	go func() {
		for i := 0; i < messageCount; i++ {
			if err := client.WriteMessage(websocket.BinaryMessage, payload("client", i)); err != nil {
				writer <- err
				return
			}
		}
		writer <- nil
	}()
	for i := 0; i < messageCount; i++ {
		_, b, err := client.ReadMessage()
		must(err)
		if !bytes.Equal(b, payload("server", i)) {
			panic("downstream payload mismatch")
		}
	}
	must(<-writer)
	must(client.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second)))
	must(<-serverDone)
	client.Close()
	return map[string]any{"mode": mode, "forwardedEachDirection": messageCount, "payloadsExact": true}
}

func main() {
	output, err := filepath.Abs(os.Args[1])
	must(err)
	binary, err := filepath.Abs(os.Args[2])
	must(err)
	must(os.MkdirAll(output, 0700))
	report := map[string]any{"passed": false, "command": os.Args, "binary": binary, "scope": "real CLI with isolated Home and local WebSocket peers"}
	defer func() {
		b, err := json.MarshalIndent(report, "", "  ")
		must(err)
		must(os.WriteFile(filepath.Join(output, "report.json"), append(b, '\n'), 0600))
		fmt.Println(string(b))
	}()
	report["results"] = []map[string]any{run(binary, output, false, false), run(binary, output, true, false), run(binary, output, true, true)}
	report["passed"] = true
}
