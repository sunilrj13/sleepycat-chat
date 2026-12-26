package ui

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// instanceFile names the file inside the data directory that holds the port
// of the running PingBox instance's wake-up listener.
const instanceFile = "instance.port"

// AcquireSingleInstance makes this process the PingBox instance for dataDir.
//
// The first caller starts a loopback listener and records its port in
// <dataDir>/instance.port. A later caller finds that port, sends "SHOW" to
// wake the running instance (which runs onWake in its own goroutine) and gets
// alreadyRunning == true. A stale port file from a crashed instance is
// detected by the failed dial and replaced.
//
// The returned release function removes the port file and closes the listener.
func AcquireSingleInstance(dataDir string, onWake func()) (release func(), alreadyRunning bool, err error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, false, err
	}
	portFile := filepath.Join(dataDir, instanceFile)

	if port := readPort(portFile); port > 0 {
		if wakeInstance(port) {
			return nil, true, nil
		}
		// Stale file: fall through and take over.
		_ = os.Remove(portFile)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, false, err
	}
	tcp := ln.Addr().(*net.TCPAddr)
	tmp := portFile + ".tmp"
	if err := os.WriteFile(tmp, []byte(strconv.Itoa(tcp.Port)+"\n"), 0o644); err != nil {
		ln.Close()
		return nil, false, err
	}
	if err := os.Rename(tmp, portFile); err != nil {
		ln.Close()
		return nil, false, err
	}
	// Lost a race with another process that wrote the file after us: defer
	// to it so exactly one instance owns the data directory.
	if other := readPort(portFile); other != 0 && other != tcp.Port {
		ln.Close()
		if wakeInstance(other) {
			return nil, true, nil
		}
		// The winner died in between; retry from the top once.
		return AcquireSingleInstance(dataDir, onWake)
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			// Read the request so the sender's write completes, then wake.
			br := bufio.NewReader(conn)
			line, _ := br.ReadString('\n')
			conn.Close()
			if strings.TrimSpace(line) == "SHOW" && onWake != nil {
				onWake()
			}
		}
	}()

	release = func() {
		if readPort(portFile) == tcp.Port {
			_ = os.Remove(portFile)
		}
		_ = ln.Close()
	}
	return release, false, nil
}

// readPort returns the recorded port, or 0 when the file is missing or bad.
func readPort(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || n <= 0 || n > 65535 {
		return 0
	}
	return n
}

// wakeInstance sends the SHOW request to a live instance.
func wakeInstance(port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 500*time.Millisecond)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	_, err = conn.Write([]byte("SHOW\n"))
	return err == nil
}
