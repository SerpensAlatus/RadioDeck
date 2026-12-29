package main

import (
	"context"
	"fmt"
 "net"
		"net/netip"
	"strings"

	"radiodeck/internal/aea"
 "radiodeck/internal/bbs"
	"radiodeck/internal/aeaserial"
	"radiodeck/internal/core"
	"radiodeck/internal/nativeax25"
	"radiodeck/internal/station"
)

type config struct {
	demo                                           bool
	net                                            networkConfig
	listen, backend, device, profile, mycall, kiss string
	baud                                           int
	peer                                           string
	fixedRTS, nativeTX                             bool
	mailbox *bbs.Store
}

func (cfg config) station() (*station.Station, error) {
	if cfg.peer != "" {
		cfg.peer = strings.ToUpper(cfg.peer)
		cfg.mycall = strings.ToUpper(cfg.mycall)
		if cfg.demo || cfg.profile != "native-ax25" || cfg.backend != "pk232" || cfg.net.fbb != "" || cfg.net.connect {
			return nil, fmt.Errorf("-ax25-peer erfordert -backend pk232 -aea-profile native-ax25 ohne Netzwerk-Engine")
		}
		if err := nativeax25.ValidatePeer(cfg.mycall, cfg.peer); err != nil {
			return nil, err
		}
	}
	if cfg.demo {
		if cfg.nativeTX || cfg.device != "" || (cfg.backend != "simulation" && cfg.backend != "auto") || cfg.net != (networkConfig{}) {
			return nil, fmt.Errorf("Demo erlaubt nur Simulation ohne Geräte- und Netzwerkkonfiguration")
		}
		return station.NewDemo(cfg.mycall)
	}
	initial := cfg.backend
	if initial == "auto" {
		initial = station.Simulation
		if cfg.device != "" {
			initial = "pk232"
		}
	}
	return station.New(cfg.mycall, initial, cfg.pk232(), cfg.direWolf())
}

func (cfg config) pk232() station.Backend {
	native := cfg.profile == "native-ax25"
	driver := "AEA " + cfg.profile + " · nur Empfang"
	profile := aea.AX25MBX
	if cfg.profile == "rawhdlc" {
		profile = aea.RAWHDLC
	}
	h := station.Hardware{
		ID: "pk232", Label: "PK-232MBX", Detail: cfg.profile + " · nur Empfang",
		Audio: "PK-232MBX", PTT: "Gesperrt bei Empfangsbereitschaft", Controls: native,
        Capabilities: station.Capabilities{PacketMonitor:true, ConnectedAX25:native, Mailbox:native && cfg.nativeTX && cfg.mailbox!=nil, FileTransfer:native && cfg.nativeTX},
	}
	if native {
		driver = "AEA native AX.25"
		h.Detail = "Native AX.25 · Start mit XMITOK OFF · ARM gesperrt"
		h.TXAllowed = cfg.nativeTX
		if cfg.nativeTX {
			h.Detail = "Native AX.25 · Start mit XMITOK OFF · ARM nach Bestätigung"
		}
		h.PTT = "PK-232MBX · XMITOK"
		h.Peer = cfg.peer
        h.OpenBBS = cfg.mailbox != nil && cfg.peer == ""
        if h.OpenBBS { h.Detail += " · Offene BBS" }
		if cfg.peer != "" {
			h.Detail += " · Direkttest mit " + cfg.peer + " · MailDrop und CMSG werden für den Test abgeschaltet"
		}
	}
	switch {
	case cfg.device == "":
		h.Unavailable = "Serielle Schnittstelle mit -aea-device angeben"
	case !aeaserial.SupportedBaud(cfg.baud):
		h.Unavailable = "Baudrate nicht unterstützt"
	case native && !privateListen(cfg.listen):
		h.Unavailable = "Native TNC-Steuerung benötigt eine lokale oder private LAN-IP"
	case !native && cfg.profile != "ax25-mbx" && cfg.profile != "rawhdlc":
		h.Unavailable = "Unbekanntes AEA-Profil"
	}
	return station.Backend{Hardware: h, Driver: driver, Start: func(ctx context.Context, c *core.Core) func() {
		if native {
			return startNative(ctx, c, cfg)
		}
		return startAEA(ctx, c, cfg.device, cfg.baud, profile, cfg.fixedRTS)
	}}
}

func (cfg config) direWolf() station.Backend {
	h := station.Hardware{
		ID: "digirig", Label: "Digirig Mobile · Dire Wolf",
		Detail: fmt.Sprintf("KISS/TCP %s · nur Empfang", cfg.kiss),
		Audio:  "Digirig über Dire Wolf", PTT: "Extern · kein TX durch RadioDeck",
 Capabilities: station.Capabilities{PacketMonitor:true},
	}
	if addr, err := netip.ParseAddrPort(cfg.kiss); err != nil || !addr.Addr().IsLoopback() || addr.Port() == 0 {
		h.Unavailable = "Für -direwolf-kiss eine lokale Loopback-IP mit Port angeben"
	}
	return station.Backend{Hardware: h, Start: func(ctx context.Context, c *core.Core) func() {
		return startDireWolf(ctx, c, cfg.kiss, new(net.Dialer).DialContext)
	}}
}
