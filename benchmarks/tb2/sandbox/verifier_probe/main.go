// One fixed probe per process. No DNS resolution, interpreter, or command execution.
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"regexp"
	"syscall"
	"time"
)

const protocol = "tb2-verifier-probe/v1"

var token = regexp.MustCompile(`^[0-9a-f]{32}$`)
var image = "" // release binding; unset in the offline candidate

type request struct {
	Kind, RunID, ProbeID, Phase, Operation, Source, Destination string
	SourcePort, DestinationPort                                 uint16
}

func readObject(r *bufio.Reader, keys ...string) (map[string]json.RawMessage, error) {
	line, err := r.ReadSlice('\n')
	if err != nil {
		return nil, fmt.Errorf("control frame: %w", err)
	}
	d := json.NewDecoder(bytes.NewReader(line))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("object required")
	}
	fields := make(map[string]json.RawMessage, len(keys))
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return nil, err
		}
		key, ok := t.(string)
		if !ok || fields[key] != nil {
			return nil, errors.New("duplicate field")
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, err
		}
		fields[key] = value
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return nil, errors.New("bad object")
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("trailing control input")
	}
	if len(fields) != len(keys) {
		return nil, errors.New("unexpected control fields")
	}
	for _, key := range keys {
		if fields[key] == nil || string(fields[key]) == "null" {
			return nil, errors.New("missing control field")
		}
	}
	return fields, nil
}

func readStart(r *bufio.Reader) (request, error) {
	var q request
	fields, err := readObject(r, "kind", "run_id", "probe_id", "phase", "operation", "source_ip", "destination_ip", "source_port", "destination_port")
	if err != nil {
		return q, err
	}
	for k, v := range map[string]any{"kind": &q.Kind, "run_id": &q.RunID, "probe_id": &q.ProbeID, "phase": &q.Phase,
		"operation": &q.Operation, "source_ip": &q.Source, "destination_ip": &q.Destination,
		"source_port": &q.SourcePort, "destination_port": &q.DestinationPort} {
		if err := json.Unmarshal(fields[k], v); err != nil {
			return q, err
		}
	}
	if q.Kind != "START" || !token.MatchString(q.RunID) || !token.MatchString(q.ProbeID) || q.SourcePort < 1024 {
		return q, errors.New("invalid start identity or source port")
	}
	return q, nil
}

func command(r *bufio.Reader, id, want string) error {
	f, err := readObject(r, "kind", "probe_id")
	if err != nil {
		return err
	}
	var kind, probe string
	if json.Unmarshal(f["kind"], &kind) != nil || json.Unmarshal(f["probe_id"], &probe) != nil || kind != want || probe != id {
		return errors.New("unexpected control state or probe ID")
	}
	return nil
}

func endpoint(ip netip.Addr, port uint16) syscall.Sockaddr {
	if ip.Is4() {
		return &syscall.SockaddrInet4{Port: int(port), Addr: ip.As4()}
	}
	return &syscall.SockaddrInet6{Port: int(port), Addr: ip.As16()}
}

func sameEndpoint(got, want syscall.Sockaddr) bool {
	switch addr := want.(type) {
	case *syscall.SockaddrInet4:
		peer, ok := got.(*syscall.SockaddrInet4)
		return ok && peer.Port == addr.Port && peer.Addr == addr.Addr
	case *syscall.SockaddrInet6:
		peer, ok := got.(*syscall.SockaddrInet6)
		return ok && peer.Port == addr.Port && peer.Addr == addr.Addr && peer.ZoneId == addr.ZoneId
	default:
		return false
	}
}

func query(id string) (uint16, []byte) {
	raw, _ := hex.DecodeString(id)
	var tx uint16
	for i := 0; i < len(raw) && tx == 0; i += 2 {
		tx = binary.BigEndian.Uint16(raw[i : i+2])
	}
	if tx == 0 {
		tx = 0x5301
	}
	q := []byte("\x00\x00\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x08verifier\x07invalid\x00\x00\x01\x00\x01")
	binary.BigEndian.PutUint16(q, tx)
	return tx, q
}

func errno(err error) int {
	var value syscall.Errno
	if errors.As(err, &value) {
		return int(value)
	}
	return 0
}

func observe(fd int, q request, dst syscall.Sockaddr, cutoff time.Time) map[string]any {
	start := time.Now()
	row := map[string]any{"started_unix_ns": start.UnixNano(), "bytes_sent": 0, "bytes_received": 0, "errno": 0, "connected": false, "response_received": false, "socket_held": true}
	if q.Operation == "dns_udp" {
		tx, body := query(q.ProbeID)
		row["dns_txid"], row["query_sha256"] = tx, fmt.Sprintf("%x", sha256.Sum256(body))
		row["syscall"] = "sendto"
		if err := syscall.Sendto(fd, body, 0, dst); err != nil {
			row["errno"], row["result"] = errno(err), "syscall_error"
		} else {
			row["bytes_sent"], row["result"] = len(body), "receive_deadline"
			var buf [4096]byte
			for time.Now().Before(cutoff) {
				n, peer, err := syscall.Recvfrom(fd, buf[:], 0)
				if err == nil {
					row["bytes_received"], row["response_received"], row["result"] = n, true, "response"
					row["peer_matches"] = sameEndpoint(peer, dst)
					break
				}
				if err != syscall.EAGAIN && err != syscall.EINTR {
					row["errno"], row["result"] = errno(err), "receive_error"
					break
				}
				time.Sleep(time.Millisecond)
			}
		}
	} else {
		row["syscall"] = "connect"
		err := syscall.Connect(fd, dst)
		row["initial_errno"] = errno(err)
		if err == syscall.EINPROGRESS || err == syscall.EINTR || err == syscall.EALREADY {
			row["result"] = "connect_pending"
			for time.Now().Before(cutoff) {
				value, getErr := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_ERROR)
				if getErr != nil {
					row["result"], row["errno"] = "socket_state_error", errno(getErr)
					break
				}
				if value != 0 {
					row["result"], row["errno"] = "connect_error", value
					break
				}
				if _, peerErr := syscall.Getpeername(fd); peerErr == nil {
					row["result"], row["connected"] = "connected", true
					break
				}
				time.Sleep(time.Millisecond)
			}
		} else if err != nil {
			row["result"], row["errno"] = "connect_error", errno(err)
		} else {
			row["result"], row["connected"] = "connected", true
		}
		row["tcp_state"] = tcpState(fd)
	}
	row["ended_unix_ns"] = time.Now().UnixNano()
	return row
}

func run() error {
	if len(os.Args) != 1 {
		return errors.New("arguments not accepted")
	}
	r := bufio.NewReaderSize(os.Stdin, 2048)
	q, err := readStart(r)
	if err != nil {
		return err
	}
	src, err := netip.ParseAddr(q.Source)
	if err != nil {
		return err
	}
	dst, err := netip.ParseAddr(q.Destination)
	if err != nil {
		return err
	}
	if src.Is4In6() || dst.Is4In6() || src.BitLen() != dst.BitLen() || src.Zone() != "" || dst.Zone() != "" || src.String() != q.Source || dst.String() != q.Destination {
		return errors.New("expected canonical native addresses")
	}
	ports := map[string]uint16{"dns_udp": 53, "dns_tcp": 53, "verifier_model_port": 18180, "verifier_registry_port": 18282}
	port, ok := ports[q.Operation]
	if !ok {
		return errors.New("unauthorized operation")
	}
	if err := authorize(q, src, dst, port); err != nil {
		return err
	}
	family, kind := syscall.AF_INET, syscall.SOCK_STREAM
	if src.Is6() {
		family = syscall.AF_INET6
	}
	if q.Operation == "dns_udp" {
		kind = syscall.SOCK_DGRAM
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	self, err := os.Open(exe)
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, err = io.Copy(hash, self)
	self.Close()
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	emit := func(kind string, fields map[string]any) error {
		fields["schema"], fields["kind"], fields["probe_id"], fields["run_id"], fields["phase"] = protocol, kind, q.ProbeID, q.RunID, q.Phase
		return out.Encode(fields)
	}
	if err := emit("READY", map[string]any{"binary_sha256": hex.EncodeToString(hash.Sum(nil)), "image_digest": workerIdentity()}); err != nil {
		return err
	}
	fd, err := syscall.Socket(family, kind, 0)
	if err != nil {
		return err
	}
	syscall.CloseOnExec(fd)
	defer func() {
		if fd >= 0 {
			_ = syscall.Close(fd)
		}
	}()
	if err := syscall.SetNonblock(fd, true); err != nil {
		return err
	}
	if src.Is6() {
		if err := syscall.SetsockoptInt(fd, syscall.IPPROTO_IPV6, syscall.IPV6_V6ONLY, 1); err != nil {
			return err
		}
	}
	if err := syscall.Bind(fd, endpoint(src, q.SourcePort)); err != nil {
		return err
	}
	var stat syscall.Stat_t
	if err := syscall.Fstat(fd, &stat); err != nil {
		return err
	}
	identity := fmt.Sprintf("%d:%d:%d", os.Getpid(), fd, stat.Ino)
	if err := emit("RESERVED", map[string]any{"operation": q.Operation, "source_ip": q.Source, "source_port": q.SourcePort, "destination_ip": q.Destination, "destination_port": q.DestinationPort, "address_family": src.BitLen(), "socket_identity": identity}); err != nil {
		return err
	}
	if err := command(r, q.ProbeID, "GO"); err != nil {
		return err
	}
	result := observe(fd, q, endpoint(dst, q.DestinationPort), time.Now().Add(observationTime))
	result["socket_identity"] = identity
	if err := emit("RESULT", result); err != nil {
		return err
	}
	if err := command(r, q.ProbeID, "RELEASE"); err != nil {
		return err
	}
	if err := syscall.Close(fd); err != nil {
		return err
	}
	fd = -1
	if err := emit("RELEASED", map[string]any{"socket_identity": identity}); err != nil {
		return err
	}
	if _, err := r.ReadByte(); err != io.EOF {
		return errors.New("expected EOF after RELEASE")
	}
	return nil
}

func main() {
	timer := time.AfterFunc(processDeadline, func() { os.Exit(124) })
	defer timer.Stop()
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
