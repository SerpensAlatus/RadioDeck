package main

import (
 "context"
 "encoding/json"
 "log"
 "mime"
 "net"
 "net/http"
 "strings"
 "sync/atomic"
 "time"

 "radiodeck/internal/bbs"
 "radiodeck/internal/core"
 "radiodeck/internal/nativeax25"
)

type mailboxEvent struct {
 event nativeax25.Event
 channel core.Channel
 epoch uint64
}
type mailboxWorker struct {
 ctx context.Context
 cancel context.CancelFunc
 core *core.Core
 store *bbs.Store
 queue chan mailboxEvent
 done chan struct{}
 last [10]core.Channel
 epoch [10]atomic.Uint64
}
func newMailboxWorker(ctx context.Context,c *core.Core,store *bbs.Store) *mailboxWorker {
 ctx,cancel:=context.WithCancel(ctx)
 return &mailboxWorker{ctx:ctx,cancel:cancel,core:c,store:store,queue:make(chan mailboxEvent,64),done:make(chan struct{})}
}
// Called from the serial owner. Never block polling or send from its callback.
func (w *mailboxWorker) event(e nativeax25.Event) {
 switch e.Kind {
 case "rx","status","link","connecting","offline","tnc_mode":
 default: return
 }
 if e.Channel<0 || e.Channel>9 {return}
 if w.ctx.Err()!=nil {return}
 c:=w.core.Snapshot().Channels[e.Channel]
 if e.Kind=="status" {
  previous:=w.last[e.Channel]
  if previous.Connected==c.Connected && previous.Peer==c.Peer {return}
  w.last[e.Channel]=c
  w.epoch[e.Channel].Add(1)
 } else if e.Kind=="link" || e.Kind=="connecting" {
  w.epoch[e.Channel].Add(1)
 } else if e.Kind=="offline" || (e.Kind=="tnc_mode" && e.Text!="tx") {
  for i:=range w.epoch {w.epoch[i].Add(1)}
 }
 select {
 case w.queue<-mailboxEvent{event:e,channel:c,epoch:w.epoch[e.Channel].Load()}:
 default: w.cancel(); log.Print("mailbox event queue overflow; disabled until session restart")
 }
}
func (w *mailboxWorker) run(radio *nativeax25.Session) {
 defer close(w.done)
 defer w.cancel()
 var sessions [10]*bbs.Session
 var peers [10]string
 for {
  select {
  case <-w.ctx.Done():return
  case v:=<-w.queue:
   if w.ctx.Err()!=nil {return}
   e,c:=v.event,v.channel
   if e.Kind=="offline" || (e.Kind=="tnc_mode" && e.Text!="tx") {
    sessions=[10]*bbs.Session{}; peers=[10]string{}; continue
   }
   if e.Kind=="link" || e.Kind=="connecting" || !c.Connected || peers[e.Channel]!=c.Peer {
    sessions[e.Channel]=nil
    peers[e.Channel]=c.Peer
   }
   if e.Kind!="rx" || !c.Connected || c.Peer=="" || v.epoch!=w.epoch[e.Channel].Load() {continue}
   current:=w.core.Snapshot()
   if current.TNCMode!="tx" || current.XMITOK!="ON" || !current.Channels[e.Channel].Connected || current.Channels[e.Channel].Peer!=c.Peer {continue}
   if sessions[e.Channel]==nil {sessions[e.Channel]=bbs.NewSession(w.store,c.Peer)}
   reply,ok:=sessions[e.Channel].Handle(e.Text)
   if !ok {continue}
   ctx,cancel:=context.WithTimeout(w.ctx,12*time.Second)
   err:=radio.Action(ctx,e.Channel,"bbs-send",strings.ToUpper(c.Peer)+"\n"+reply)
   cancel()
   if err!=nil {log.Printf("mailbox reply failed: %v",err)}
  }
 }
}

// The station cockpit has no authentication. Restrict mailbox contents to
// direct loopback requests, matching native TNC control's existing boundary.
func mailboxHandler(store *bbs.Store) http.HandlerFunc {
 return func(w http.ResponseWriter,r *http.Request) {
  host,_,err:=net.SplitHostPort(r.RemoteAddr)
  ip:=net.ParseIP(host)
  if err!=nil || ip==nil || !ip.IsLoopback() {http.Error(w,"loopback only",403);return}
  requestHost:=r.Host
  if h,_,e:=net.SplitHostPort(requestHost);e==nil {requestHost=h}
  requestIP:=net.ParseIP(strings.Trim(requestHost,"[]"))
  if !strings.EqualFold(requestHost,"localhost") && (requestIP==nil || !requestIP.IsLoopback()) {http.Error(w,"loopback host only",403);return}
  w.Header().Set("Cache-Control","no-store")
  w.Header().Set("X-Content-Type-Options","nosniff")
  if store==nil {http.Error(w,"mailbox disabled",404);return}
  if r.URL.Query().Get("bulletin")=="1" {
   switch r.Method {
   case "GET":
    text,err:=store.Bulletin()
    if err!=nil {http.Error(w,"bulletin unavailable",500);return}
    w.Header().Set("Content-Type","application/json")
    json.NewEncoder(w).Encode(map[string]string{"text":text})
   case "POST":
    var v struct {Text string `json:"text"`}
    if !readAction(w,r,&v) {return}
    if err:=store.Publish(v.Text);err!=nil {http.Error(w,err.Error(),400);return}
    w.WriteHeader(204)
   default: http.Error(w,"method",405)
   }
   return
  }
  if r.Method!="GET" {http.Error(w,"method",405);return}
  if id:=r.URL.Query().Get("file");id!="" {
   item,data,err:=store.ReadFile(id)
   if err!=nil {http.NotFound(w,r);return}
   w.Header().Set("Content-Type","application/octet-stream")
   w.Header().Set("Content-Disposition",mime.FormatMediaType("attachment",map[string]string{"filename":item.Name}))
   w.Write(data)
   return
  }
  items,err:=store.List()
  if err!=nil {http.Error(w,"mailbox storage unavailable",500);return}
  w.Header().Set("Content-Type","application/json")
  json.NewEncoder(w).Encode(items)
 }
}
