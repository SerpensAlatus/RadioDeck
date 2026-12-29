package main

import (
 "context"
 "encoding/json"
 "log"
 "mime"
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
  if previous.Connected==c.Connected && previous.Peer==c.Peer && previous.Direction==c.Direction {return}
  w.last[e.Channel]=c
  w.epoch[e.Channel].Add(1)
 } else if e.Kind=="link" || e.Kind=="connecting" {
  // Recheck the next confirmed CO status even if the snapshot is unchanged.
  w.last[e.Channel]=core.Channel{}
  w.epoch[e.Channel].Add(1)
 } else if e.Kind=="offline" || (e.Kind=="tnc_mode" && e.Text!="tx") {
  for i:=range w.epoch {w.epoch[i].Add(1);w.last[i]=core.Channel{}}
 }
 select {
 case w.queue<-mailboxEvent{event:e,channel:c,epoch:w.epoch[e.Channel].Load()}:
 default: w.cancel(); log.Print("mailbox event queue overflow; disabled until session restart")
 }
}
type mailboxRadio interface {
 Action(context.Context,int,string,string) error
}
func (w *mailboxWorker) run(radio mailboxRadio) {
 defer close(w.done)
 defer w.cancel()
 var sessions [10]*bbs.Session
 var peers [10]string
 var greeted [10]bool
 // Never greet based on a raw link message: require a fresh confirmed
 // channel status, inbound direction and the existing explicit TX permission.
 valid:=func(v mailboxEvent) bool {
  e,c:=v.event,v.channel
  if !c.Connected || c.Peer=="" || v.epoch!=w.epoch[e.Channel].Load() {return false}
  current:=w.core.Snapshot()
  actual:=current.Channels[e.Channel]
  return current.TNCMode=="tx" && current.XMITOK=="ON" && actual.Connected && strings.EqualFold(actual.Peer,c.Peer)
 }
 send:=func(v mailboxEvent,reply string) (attempted,accepted bool) {
  if !valid(v) {return false,false}
  ctx,cancel:=context.WithTimeout(w.ctx,12*time.Second)
  defer cancel()
  if err:=radio.Action(ctx,v.event.Channel,"bbs-send",strings.ToUpper(v.channel.Peer)+"\n"+reply);err!=nil {
   log.Printf("mailbox reply failed on CH %d to %s: %v",v.event.Channel,v.channel.Peer,err);return true,false
  }
  return true,true
 }
 for {
  select {
  case <-w.ctx.Done():return
  case v:=<-w.queue:
   if w.ctx.Err()!=nil {return}
   e,c:=v.event,v.channel
   if e.Kind=="offline" || (e.Kind=="tnc_mode" && e.Text!="tx") {
    sessions=[10]*bbs.Session{}; peers=[10]string{}; greeted=[10]bool{}; continue
   }
   if e.Kind=="connecting" || (e.Kind=="link" && strings.Contains(strings.ToUpper(e.Text),"DISCONNECTED")) || !c.Connected || peers[e.Channel]!=c.Peer {
    sessions[e.Channel]=nil
    greeted[e.Channel]=false
    peers[e.Channel]=c.Peer
   }
   if !valid(v) {continue}
   if (e.Kind=="status" || e.Kind=="rx") && c.Direction=="inbound" && !greeted[e.Channel] {
    if sessions[e.Channel]==nil {sessions[e.Channel]=bbs.NewSession(w.store,c.Peer)}
    session:=sessions[e.Channel]
    local:=w.core.Snapshot().MYCALL
    for i,reply:=range session.Welcome(local) {
     attempted,accepted:=send(v,reply)
     // Do not lose the greeting if a stale event was skipped before sending.
     // Do not retry an uncertain transmission automatically.
     if i==0 && attempted {greeted[e.Channel]=true}
     if i==0 && accepted {log.Printf("BBS welcome accepted by TNC on CH %d for %s",e.Channel,c.Peer)}
     if !accepted {break}
    }
    if e.Kind=="status" {continue}
   }
   if e.Kind!="rx" {continue}
   if sessions[e.Channel]==nil {sessions[e.Channel]=bbs.NewSession(w.store,c.Peer)}
   reply,ok:=sessions[e.Channel].Handle(e.Text)
   if ok {send(v,reply)}
  }
 }
}

// The station cockpit has no authentication. Restrict mailbox contents to
// direct trusted LAN or loopback requests, matching native TNC control.
func mailboxHandler(store *bbs.Store, stationCall ...func() string) http.HandlerFunc {
 return func(w http.ResponseWriter,r *http.Request) {
  if !privateRequest(r) {http.Error(w,"Private LAN only",403);return}
  w.Header().Set("Cache-Control","no-store")
  w.Header().Set("X-Content-Type-Options","nosniff")
  if store==nil {http.Error(w,"mailbox disabled",404);return}
  if r.URL.Query().Get("alerts")=="1" {
   if r.Method!="GET" {http.Error(w,"method",405);return}
   local:=""
   if len(stationCall)>0 {local=stationCall[0]()}
   mail,files,err:=store.Unread(local)
   if err!=nil {http.Error(w,"mailbox unavailable",500);return}
   w.Header().Set("Content-Type","application/json")
   json.NewEncoder(w).Encode(map[string]int{"mail":mail,"files":files})
   return
  }
  if r.URL.Query().Get("admin")=="1" {
   if r.Method=="GET" {
    items,err:=store.List()
    if err!=nil {http.Error(w,"mailbox unavailable",500);return}
    boards,posts,err:=store.BoardSnapshot()
    if err!=nil {http.Error(w,"boards unavailable",500);return}
    info,err:=store.Info()
    if err!=nil {http.Error(w,"info unavailable",500);return}
    news,err:=store.Bulletin()
    if err!=nil {http.Error(w,"news unavailable",500);return}
    w.Header().Set("Content-Type","application/json")
    json.NewEncoder(w).Encode(map[string]any{"items":items,"boards":boards,"posts":posts,"info":info,"news":news})
    return
   }
   if r.Method!="POST" {http.Error(w,"method",405);return}
   var v struct {
    Action string `json:"action"`
    ID string `json:"id"`
    Board string `json:"board"`
    To string `json:"to"`
    Subject string `json:"subject"`
    Text string `json:"text"`
   }
   if !readActionLimit(w,r,&v,32768) {return}
   var err error
   switch v.Action {
   case "post":
    err=store.SavePost(bbs.Post{ID:v.ID,Board:v.Board,Subject:v.Subject,Text:v.Text})
   case "create-board": err=store.CreateBoard(v.Board)
   case "delete-board": err=store.DeleteBoard(v.Board)
   case "delete-post": err=store.DeletePost(v.ID)
   case "delete-item": err=store.DeleteItem(v.ID)
   case "seen": err=store.MarkSeen(v.ID)
   case "info": err=store.PublishInfo(v.Text)
   case "news": err=store.Publish(v.Text)
   case "message":
    if len(stationCall)==0 {http.Error(w,"station callsign unavailable",400);return}
    err=store.SaveOutgoingMessage(stationCall[0](),v.To,v.Subject,v.Text)
   default: http.Error(w,"unknown mailbox action",400);return
   }
   if err!=nil {http.Error(w,err.Error(),400);return}
   w.WriteHeader(204)
   return
  }
  if r.URL.Query().Get("bulletin")=="1" || r.URL.Query().Get("info")=="1" {
   read,write:=store.Bulletin,store.Publish
   if r.URL.Query().Get("info")=="1" {read,write=store.Info,store.PublishInfo}
   switch r.Method {
   case "GET":
    text,err:=read()
    if err!=nil {http.Error(w,"bulletin unavailable",500);return}
    w.Header().Set("Content-Type","application/json")
    json.NewEncoder(w).Encode(map[string]string{"text":text})
   case "POST":
    var v struct {Text string `json:"text"`}
    if !readAction(w,r,&v) {return}
    if err:=write(v.Text);err!=nil {http.Error(w,err.Error(),400);return}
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
