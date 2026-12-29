package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"radiodeck/internal/core"
 "radiodeck/internal/bbs"
	"radiodeck/internal/nativeax25"
	"radiodeck/internal/network"
	"radiodeck/internal/station"
	"radiodeck/webui"
)

func handler(c *station.Station, nodes *network.Manager, stores ...*bbs.Store) http.Handler {
	mux := http.NewServeMux()
 var store *bbs.Store
 if len(stores)>0 {store=stores[0]}
 mux.HandleFunc("/api/mailbox",mailboxHandler(store, func() string {return c.Snapshot().MYCALL}))
	mux.Handle("/api/network", networkHandler(nodes))
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			http.Error(w, "method", 405)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(c.Snapshot())
	})
	mux.HandleFunc("/api/action", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			http.Error(w, "method", 405)
			return
		}
		var v station.Request
		if !readAction(w, r, &v) {
			return
		}
		if err := c.Execute(v); err != nil {
			status := 400
			if errors.Is(err, station.ErrStale) {
				status = http.StatusPreconditionFailed
			} else if errors.Is(err, station.ErrConfirm) || errors.Is(err, nativeax25.ErrConfirmationRequired) || strings.Contains(err.Error(), "Bestätigung erforderlich") {
				status = 409
			}
			http.Error(w, err.Error(), status)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := conn.CloseRead(r.Context())
		changes, cancel := c.Subscribe()
		defer cancel()
		send := func() error {
			ctx, stop := context.WithTimeout(r.Context(), 5*time.Second)
			defer stop()
			return wsjson.Write(ctx, conn, c.Snapshot())
		}
		if send() != nil {
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-changes:
				if send() != nil {
					return
				}
			}
		}
	})
	mux.Handle("/", http.FileServer(http.FS(webui.Files)))
	return mux
}
func readAction(w http.ResponseWriter, r *http.Request, v any) bool {
 return readActionLimit(w,r,v,4096)
}
func readActionLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != "application/json" {
		http.Error(w, "application/json required", 415)
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host != r.Host || (u.Scheme != "http" && u.Scheme != "https") {
			http.Error(w, "origin denied", 403)
			return false
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "Ungültige Anfrage", 400)
		return false
	}
	return true
}

func main() {
	var cfg config
 var mailboxDir string
 flag.StringVar(&mailboxDir,"bbs-dir","","Opt-in mailbox storage directory (native AX.25, private LAN or loopback)")
	flag.BoolVar(&cfg.demo, "demo", false, "Nur Simulation mit virtuellem Packet-Verkehr und flüchtigem Testnetz")
	flag.StringVar(&cfg.listen, "listen", "127.0.0.1:8080", "HTTP listen address")
	flag.StringVar(&cfg.backend, "backend", "auto", "auto, simulation, pk232 oder digirig")
	flag.StringVar(&cfg.kiss, "direwolf-kiss", "127.0.0.1:8001", "lokaler Dire Wolf KISS/TCP-Endpunkt")
	flag.StringVar(&cfg.device, "aea-device", "", "explizit freigegebene serielle Schnittstelle")
	flag.IntVar(&cfg.baud, "aea-baud", 9600, "serielle Baudrate")
	flag.StringVar(&cfg.profile, "aea-profile", "native-ax25", "ax25-mbx, rawhdlc oder native-ax25")
	flag.StringVar(&cfg.peer, "ax25-peer", "", "Direkter AX.25-Test mit 1200 Bd, Gegenrufzeichen mit SSID 1–15")
	flag.BoolVar(&cfg.nativeTX, "native-tx", false, "explizites ARM im lokalen Cockpit ermöglichen, Start bleibt RX")
	flag.BoolVar(&cfg.fixedRTS, "aea-fixed-rts", false, "RTS und DTR fest setzen")
	flag.StringVar(&cfg.mycall, "mycall", "N0CALL", "Stationsrufzeichen")
	cfg.net.flags()
	flag.Parse()
 if mailboxDir!="" {
  if cfg.demo || !cfg.nativeTX || cfg.profile!="native-ax25" || !privateListen(cfg.listen) {
   log.Fatal("-bbs-dir requires native AX.25, -native-tx and a private LAN or loopback listen address; unavailable in demo")
  }
  var err error
  cfg.mailbox,err=bbs.Open(mailboxDir)
  if err!=nil {log.Fatal(err)}
 }
	if err := serve(cfg); err != nil {
		log.Fatal(err)
	}
}

func serve(cfg config) error {
	if cfg.peer != "" && (cfg.net.fbb != "" || cfg.net.connect) {
		return errors.New("Netzwerk-Engine im AX.25-Direkttest gesperrt")
	}
	listener, err := net.Listen("tcp", cfg.listen)
	if err != nil {
		return err
	}
	defer listener.Close()
	var nodes *network.Manager
	if cfg.demo {
		nodes = network.NewDemo()
	} else {
		nodes, err = cfg.net.open(cfg.listen)
	}
	if err != nil {
		return err
	}
	if nodes != nil {
		defer nodes.Close()
	}
	s, err := cfg.station()
	if err != nil {
		return err
	}
	defer s.Close()
	log.Printf("RadioDeck – DARCP %s: http://%s", core.Version, listener.Addr())
	h := handler(s, nodes, cfg.mailbox)
	if cfg.demo {
        h = demoLAN(h)
    } else if cfg.profile == "native-ax25" && privateListen(cfg.listen) {
        next := h
        h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
            if !privateRequest(r) { http.Error(w, "Private LAN only", 403); return }
            next.ServeHTTP(w,r)
        })
    }
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		server.Close()
	}()
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Bind station control to a concrete LAN or loopback IP, not a public interface.
func privateIP(ip net.IP) bool { return ip != nil && (ip.IsLoopback() || ip.IsPrivate()) }
func privateListen(addr string) bool {
    host, _, err := net.SplitHostPort(addr)
    return err == nil && privateIP(net.ParseIP(host))
}
func privateRequest(r *http.Request) bool {
    host, _, err := net.SplitHostPort(r.RemoteAddr)
    if err != nil || !privateIP(net.ParseIP(host)) { return false }
    host = r.Host
    if h, _, e := net.SplitHostPort(host); e == nil { host = h }
    return strings.EqualFold(host, "localhost") || privateIP(net.ParseIP(strings.Trim(host, "[]")))
}

// Keep the demonstration on loopback and private LAN addresses only.
func demoLAN(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		ip := net.ParseIP(host)
		if !ip.IsLoopback() && !ip.IsPrivate() {
			http.Error(w, "Demo nur im lokalen Netz", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
