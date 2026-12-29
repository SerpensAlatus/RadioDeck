package main

import (
 "context"
 "strings"
 "testing"
 "time"

 "radiodeck/internal/bbs"
 "radiodeck/internal/core"
 "radiodeck/internal/nativeax25"
)

type fakeMailboxRadio struct { sends chan sentMailboxFrame }
type sentMailboxFrame struct { ch int; text string }
func (r fakeMailboxRadio) Action(ctx context.Context,ch int,kind,text string) error {
 select {case r.sends<-sentMailboxFrame{ch,text}:return nil;case <-ctx.Done():return ctx.Err()}
}

func TestMailboxWelcomeOnConfirmedInboundOnly(t *testing.T) {
 store,err:=bbs.Open(t.TempDir())
 if err!=nil {t.Fatal(err)}
 if err:=store.Publish("Welcome news");err!=nil {t.Fatal(err)}
 c:=core.New()
 c.Reset("test","DG2GSV",false)
 c.NativeEvent(0,"tnc_mode","tx",0)
 w:=newMailboxWorker(t.Context(),c,store)
 r:=fakeMailboxRadio{make(chan sentMailboxFrame,16)}
 go w.run(r)
 defer func(){w.cancel();<-w.done}()
 event:=func(ch int,kind,text string) {
  c.NativeEvent(ch,kind,text,0)
  w.event(nativeax25.Event{Channel:ch,Kind:kind,Text:text})
 }
 expect:=func(ch int,part string) {
  t.Helper()
  select {
  case frame:=<-r.sends:
   if frame.ch!=ch || !strings.Contains(frame.text,part) {t.Fatalf("got %+v, want ch %d %q",frame,ch,part)}
  case <-time.After(2*time.Second):t.Fatal("missing frame",part)
  }
 }
 // First CO status can be connected immediately after ARM.
 event(0,"link","*** CONNECTED to DG3GMS")
 event(0,"status","41000DG3GMS")
 expect(0,"DG3GMS\nBBS OK WELCOME DG3GMS")
 expect(0,"DG3GMS\nBBS OK NEWS Welcome news")
 // Duplicate link indications must not restart the session or greet twice.
 event(0,"link","*** CONNECTED to DG3GMS")
 event(0,"status","41000DG3GMS")
 event(0,"rx","ordinary chat")
 event(0,"rx","BBS")
 expect(0,"BBS OK MENU")
 // Outbound connects are normal chat (no automated welcome).
 event(1,"status","00000")
 event(1,"connecting","Connect DG3GMS")
 event(1,"status","41000DG3GMS")
 event(1,"rx","BBS")
 expect(1,"BBS OK WELCOME NEWS: Welcome news")
 // After a confirmed disconnect and reconnect, greet again.
 event(0,"link","*** DISCONNECTED")
 event(0,"status","00000")
 event(0,"link","*** CONNECTED to DG3GMS")
 event(0,"status","41000DG3GMS")
 expect(0,"BBS OK WELCOME DG3GMS")
 expect(0,"BBS OK NEWS Welcome news")
 // Disarm clears state and forbids automatic transmission.
 event(0,"tnc_mode","rx")
 event(2,"status","00000")
 event(2,"status","41000DG3GMS")
 select {case frame:=<-r.sends:t.Fatal("unexpected disarmed reply",frame);case <-time.After(30*time.Millisecond):}
}
