package bbs

import (
 "crypto/sha256"
 "fmt"
 "testing"
)
func TestMailboxAndUpload(t *testing.T) {
 store,err:=Open(t.TempDir())
 if err!=nil { t.Fatal(err) }
 session:=NewSession(store,"DG2GSV-4")
 check:=func(command,want string) {
  t.Helper()
  got,ok:=session.Handle(command)
  if !ok || got!=want { t.Fatalf("%q => %q (%t), want %q",command,got,ok,want) }
 }
 for _,line:=range []string{"hello","BBS OK END saved","BBS ERR unknown command; BBS HELP","BBS RadioDeck: MAIL <text>"} {
  if _,ok:=session.Handle(line);ok {t.Fatalf("non-command consumed: %q",line)}
 }
 check("BBS MAIL Hello station","BBS OK MAIL saved")
 check("BBS PUT ../bad 3 abc","BBS ERR PUT name size sha256")
 check(fmt.Sprintf("BBS PUT test.txt 3 %x",sha256.Sum256([]byte("abc"))),"BBS OK PUT 0")
 check("BBS DATA 1 61","BBS ERR expected offset 0")
 check("BBS DATA 0 61","BBS OK DATA 1")
 check("BBS DATA 0 61","BBS OK DATA 1")
 check("BBS END","BBS ERR size or SHA256 mismatch")
 check("BBS DATA 1 6263","BBS OK DATA 3")
 check("BBS END","BBS OK END saved")
 check("BBS END","BBS ERR no upload")
 reopened,err:=Open(store.dir)
 if err!=nil {t.Fatal(err)}
 items,err:=reopened.List()
 if err!=nil || len(items)!=2 {t.Fatalf("%+v %v",items,err)}
 for _,item:=range items {
  if item.Name!="" {
   _,data,err:=reopened.ReadFile(item.ID)
   if err!=nil || string(data)!="abc" {t.Fatalf("%s %v",data,err)}
  } else if item.From!="DG2GSV-4" || item.Text!="Hello station" {t.Fatal(item)}
 }
}
func TestAbortAndIsolation(t *testing.T) {
 store,_:=Open(t.TempDir())
 a,b:=NewSession(store,"TEST-1"),NewSession(store,"TEST-2")
 a.Handle(fmt.Sprintf("BBS PUT a 1 %x",sha256.Sum256([]byte("a"))))
 if got,_:=b.Handle("BBS DATA 0 61");got!="BBS ERR no upload or invalid DATA" {t.Fatal(got)}
 a.Handle("BBS ABORT")
 if got,_:=a.Handle("BBS END");got!="BBS ERR no upload" {t.Fatal(got)}
 if items,_:=store.List();len(items)!=0 {t.Fatal(items)}
}

func TestInteractivePublicBulletin(t *testing.T) {
 store,err:=Open(t.TempDir())
 if err!=nil {t.Fatal(err)}
 if err:=store.Publish("Club test tonight");err!=nil {t.Fatal(err)}
 peer:=NewSession(store,"TEST-1")
 if _,ok:=peer.Handle("PING");ok {t.Fatal("ordinary chat interpreted")}
 if menu,ok:=peer.Handle("BBS");!ok || menu=="" {t.Fatal(menu)}
 for _,tc:=range []struct{command,want string}{
  {"PING","BBS OK PONG"},
  {"NEWS","BBS OK NEWS Club test tonight"},
  {"MAIL Hello","BBS OK MAIL saved"},
  {"QUIT","BBS OK QUIT; back to chat"},
 } {
  if answer,ok:=peer.Handle(tc.command);!ok || answer!=tc.want {t.Fatal(tc.command,answer)}
 }
 if _,ok:=peer.Handle("PING");ok {t.Fatal("BBS mode still active")}
 if got,_:=NewSession(store,"TEST-2").Handle("BBS NEWS");got!="BBS OK NEWS Club test tonight"{t.Fatal(got)}
}
