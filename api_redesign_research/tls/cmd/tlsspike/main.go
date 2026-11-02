package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	spike "uxm-tls-spike"
)

func main() {
	if e := run(); e != nil {
		log.Fatal(e)
	}
}
func run() error {
	addr := flag.String("addr", "0.0.0.0:8765", "listening address")
	state := flag.String("state-dir", "./state", "certificate state directory")
	media := flag.String("media", "", "required audio file")
	relay := flag.String("relay", "../../UX-Music-Mobile/UX-Music-TVTests/Fixtures/relay-sample.aac", "AAC-LC ADTS fixture")
	flag.Parse()
	if *media == "" {
		return errors.New("-media is required")
	}
	hosts := []string{"127.0.0.1", "::1"}
	if name, e := os.Hostname(); e == nil {
		hosts = append(hosts, name)
		if !strings.HasSuffix(name, ".local") {
			hosts = append(hosts, name+".local")
		}
	}
	interfaces, e := net.Interfaces()
	if e != nil {
		return e
	}
	var ips []string
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, e := iface.Addrs()
		if e != nil {
			return e
		}
		for _, a := range addresses {
			ip, _, e := net.ParseCIDR(a.String())
			if e != nil || ip.IsLoopback() || ip.IsUnspecified() {
				continue
			}
			hosts = append(hosts, ip.String())
			host := ip.String()
			if ip.To4() == nil && ip.IsLinkLocalUnicast() {
				host += "%" + iface.Name
			}
			ips = append(ips, host)
		}
	}
	bindHost, _, e := net.SplitHostPort(*addr)
	if e != nil {
		return e
	}
	if bindHost != "" && bindHost != "0.0.0.0" && bindHost != "::" {
		hosts = append(hosts, bindHost)
	}
	identity, e := spike.LoadOrCreate(*state, hosts)
	if e != nil {
		return e
	}
	token, e := spike.RandomToken()
	if e != nil {
		return e
	}
	handler, e := spike.NewServer(spike.Config{Identity: identity, Token: token, MediaPath: *media, RelayPath: *relay})
	if e != nil {
		return e
	}
	defer handler.Close()
	// The wildcard default uses a dual-stack listener where the OS supports it.
	listenAddr := *addr
	if bindHost == "0.0.0.0" {
		_, port, _ := net.SplitHostPort(*addr)
		listenAddr = net.JoinHostPort("", port)
	}
	listener, e := net.Listen("tcp", listenAddr)
	if e != nil {
		return e
	}
	defer listener.Close()
	port := fmt.Sprint(listener.Addr().(*net.TCPAddr).Port)
	fmt.Printf("SPKI SHA-256 base64url: %s\nSPKI SHA-256 hex: %s\nBearer token: %s\n", identity.Fingerprint, identity.HexFingerprint, token)
	for _, ip := range ips {
		u := url.URL{Scheme: "https", Host: net.JoinHostPort(ip, port)}
		fmt.Printf("Listening URL: %s\n", u.String())
	}
	fmt.Printf("Local URL: https://localhost:%s\n", port)
	host := "localhost"
	if len(ips) > 0 {
		host = ips[0]
	}
	for _, ip := range ips {
		if parsed := net.ParseIP(ip); parsed != nil && parsed.To4() != nil && !parsed.IsLinkLocalUnicast() {
			host = ip
			break
		}
	}
	if bindHost != "" && bindHost != "0.0.0.0" && bindHost != "::" {
		host = bindHost
	}
	q := url.Values{"host": {host}, "port": {port}, "secret": {token}, "fingerprint": {identity.Fingerprint}}
	fmt.Printf("Pairing URI: uxmusic://pair?%s\n", q.Encode())
	srv := &http.Server{Handler: handler, TLSConfig: spike.TLSConfig(identity), ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		handler.Close()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	e = srv.ServeTLS(listener, "", "")
	if errors.Is(e, http.ErrServerClosed) {
		return nil
	}
	return e
}
