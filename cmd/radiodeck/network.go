package main

import (
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"radiodeck/internal/network"
)

type networkConfig struct {
	file, fbb, user, passwordFile string
	connect                       bool
}

func (cfg *networkConfig) flags() {
	flag.StringVar(&cfg.file, "network-file", "", "Node-Datei (Standard im Benutzer-Konfigurationsordner unter radiodeck/nodes.json)")
	flag.StringVar(&cfg.fbb, "linbpq-fbb", "", "LinBPQ aktivieren über lokalen FBBPORT, z. B. 127.0.0.1:8011")
	flag.StringVar(&cfg.user, "linbpq-user", "", "LinBPQ-Benutzer ohne SYSOP-Rechte")
	flag.StringVar(&cfg.passwordFile, "linbpq-password-file", "", "Datei mit LinBPQ-Passwort")
	flag.BoolVar(&cfg.connect, "linbpq-connect", false, "Ausgehende LinBPQ-Verbindungen erlauben (auch über Funk)")
}

func (cfg networkConfig) open(listen string) (*network.Manager, error) {
	if addr, err := netip.ParseAddrPort(listen); err != nil || !addr.Addr().IsLoopback() {
		if cfg.fbb != "" || cfg.connect {
			return nil, errors.New("LinBPQ-Steuerung nur bei lokaler HTTP-Bindung")
		}
		return nil, nil
	}
	if cfg.file == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		cfg.file = filepath.Join(dir, "radiodeck", "nodes.json")
	}
	var engine network.Engine
	if cfg.fbb != "" {
		pw, err := os.ReadFile(cfg.passwordFile)
		if err != nil {
			return nil, errors.New("LinBPQ-Passwortdatei nicht lesbar")
		}
		engine, err = network.NewLinBPQ(cfg.fbb, cfg.user, strings.TrimSuffix(strings.TrimSuffix(string(pw), "\n"), "\r"))
		if err != nil {
			return nil, err
		}
	} else if cfg.connect {
		return nil, errors.New("-linbpq-connect benötigt -linbpq-fbb")
	}
	return network.New(cfg.file, engine, cfg.connect)
}

func networkHandler(nodes *network.Manager) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if nodes == nil {
			http.Error(w, "Network benötigt eine lokale HTTP-Bindung", http.StatusForbidden)
			return
		}
		switch r.Method {
		case http.MethodGet:
		case http.MethodPost:
			var req network.Request
			if !readAction(w, r, &req) {
				return
			}
			if err := nodes.Execute(req); err != nil {
				code := http.StatusBadRequest
				if errors.Is(err, network.ErrStale) {
					code = http.StatusConflict
				}
				http.Error(w, err.Error(), code)
				return
			}
		default:
			http.Error(w, "method", 405)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(nodes.Snapshot())
	})
}
