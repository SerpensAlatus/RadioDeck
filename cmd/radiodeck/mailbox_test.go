package main

import (
 "crypto/sha256"
 "encoding/json"
 "fmt"
 "net/http/httptest"
 "strings"
 "testing"

 "radiodeck/internal/bbs"
)

func TestMailboxHTTP(t *testing.T) {
 store,err:=bbs.Open(t.TempDir())
 if err!=nil {t.Fatal(err)}
 s:=bbs.NewSession(store,"TEST-1")
 for _, command:=range []string{"BBS MAIL TEST-2","Test subject","Hello station","/EX",fmt.Sprintf("BBS PUT demo.txt 3 %x",sha256.Sum256([]byte("abc"))),"BBS DATA 0 616263","BBS END"} {
  reply,ok:=s.Handle(command)
  if !ok || !strings.HasPrefix(reply,"BBS OK "){ t.Fatalf("%s: %s",command,reply) }
 }
 h:=mailboxHandler(store)
 get:=func(url,addr string)*httptest.ResponseRecorder {
  t.Helper()
  r:=httptest.NewRequest("GET",url,nil)
  r.RemoteAddr=addr
  w:=httptest.NewRecorder()
  h.ServeHTTP(w,r)
  return w
 }
 w:=get("http://127.0.0.1/api/mailbox","127.0.0.1:1234")
 if w.Code!=200 {t.Fatal(w.Code,w.Body.String())}
 if w:=get("http://192.168.178.39:8767/api/mailbox","192.168.178.20:1234");w.Code!=200 {t.Fatal(w.Code,w.Body.String())}
 var records []bbs.Item
 if err:=json.Unmarshal(w.Body.Bytes(),&records);err!=nil || len(records)!=2 {t.Fatal(err,records)}
 for _,item:=range records {
  if item.Name!="" {
   file:=get("http://127.0.0.1/api/mailbox?file="+item.ID,"127.0.0.1:1234")
   if file.Code!=200 || file.Body.String()!="abc" || !strings.Contains(file.Header().Get("Content-Disposition"),"attachment") {
    t.Fatal(file.Code,file.Body.String(),file.Header())
   }
  }
 }
 for _,tc:=range []struct{url,addr string}{
  {"http://127.0.0.1/api/mailbox","192.0.2.1:1234"},
  {"http://example.invalid/api/mailbox","127.0.0.1:1234"},
 } {if w:=get(tc.url,tc.addr);w.Code!=403 {t.Fatal(w.Code)}}
 if w:=get("http://127.0.0.1/api/mailbox?file=../secret","127.0.0.1:1234");w.Code!=404 {t.Fatal(w.Code)}
}

func TestPublishBulletinOnlyFromLocalOrigin(t *testing.T) {
 store,err:=bbs.Open(t.TempDir())
 if err!=nil {t.Fatal(err)}
 h:=mailboxHandler(store)
 post:=func(origin string)*httptest.ResponseRecorder {
  r:=httptest.NewRequest("POST","http://127.0.0.1/api/mailbox?bulletin=1",strings.NewReader(`{"text":"RadioDeck test bulletin"}`))
  r.RemoteAddr="127.0.0.1:1234"
  r.Header.Set("Content-Type","application/json")
  r.Header.Set("Origin",origin)
  w:=httptest.NewRecorder()
  h.ServeHTTP(w,r)
  return w
 }
 if w:=post("http://example.invalid");w.Code!=403 {t.Fatal(w.Code)}
 if w:=post("http://127.0.0.1");w.Code!=204 {t.Fatal(w.Code,w.Body.String())}
 if reply,_:=bbs.NewSession(store,"TEST-1").Handle("BBS NEWS");reply!="BBS OK NEWS RadioDeck test bulletin" {t.Fatal(reply)}
}

func TestAdminBoardsAndMessages(t *testing.T) {
 store,err:=bbs.Open(t.TempDir())
 if err!=nil {t.Fatal(err)}
 h:=mailboxHandler(store,func()string{return "TEST-1"})
 post:=func(body string) {
  t.Helper()
  r:=httptest.NewRequest("POST","http://127.0.0.1/api/mailbox?admin=1",strings.NewReader(body))
  r.RemoteAddr="127.0.0.1:1234"
  r.Header.Set("Content-Type","application/json")
  r.Header.Set("Origin","http://127.0.0.1")
  w:=httptest.NewRecorder()
  h.ServeHTTP(w,r)
  if w.Code!=204 {t.Fatal(w.Code,w.Body.String())}
 }
 post(`{"action":"message","to":"TEST-2","subject":"Hello","text":"Reply online"}`)
 post(`{"action":"post","board":"GENERAL","subject":"Meeting","text":"Club evening"}`)
 post(`{"action":"info","text":"Test station"}`)
 post(`{"action":"news","text":"Test news"}`)
 items,_:=store.List()
 posts,_:=store.Posts()
 if len(items)!=1 || len(posts)!=1 {t.Fatal(items,posts)}
 post(fmt.Sprintf(`{"action":"post","id":%q,"board":"GENERAL","subject":"Updated","text":"Updated club evening"}`,posts[0].ID))
 peer:=bbs.NewSession(store,"TEST-2")
 if reply,_:=peer.Handle("BBS");reply!="BBS OK WELCOME NEWS: Test news | HELP for menu" {t.Fatal(reply)}
 if reply,_:=peer.Handle("READ "+items[0].ID);reply!="BBS OK READ Reply online" {t.Fatal(reply)}
 if reply,_:=peer.Handle("BREAD "+posts[0].ID);reply!="BBS OK BREAD Updated club evening" {t.Fatal(reply)}
 post(fmt.Sprintf(`{"action":"delete-post","id":%q}`,posts[0].ID))
 post(fmt.Sprintf(`{"action":"delete-item","id":%q}`,items[0].ID))
}

func TestLongBulletinAndUnreadHTTP(t *testing.T) {
 store,err:=bbs.Open(t.TempDir())
 if err!=nil {t.Fatal(err)}
 h:=mailboxHandler(store,func()string{return "TEST"})
 request:=func(method,path,body string)*httptest.ResponseRecorder {
  t.Helper()
  r:=httptest.NewRequest(method,"http://127.0.0.1/api/mailbox?"+path,strings.NewReader(body))
  r.RemoteAddr="127.0.0.1:1234"
  r.Header.Set("Content-Type","application/json")
  w:=httptest.NewRecorder()
  h.ServeHTTP(w,r)
  return w
 }
 body,_:=json.Marshal(map[string]string{"action":"post","board":"ALL","subject":"Long","text":strings.Repeat("a",4096)})
 if w:=request("POST","admin=1",string(body));w.Code!=204 {t.Fatal(w.Code,w.Body.String())}
 if err:=store.SaveMessage("TEST-1","TEST","Hello","Incoming");err!=nil {t.Fatal(err)}
 items,_:=store.List()
 check:=func(want int){t.Helper();w:=request("GET","alerts=1","");var v map[string]int;if w.Code!=200 || json.Unmarshal(w.Body.Bytes(),&v)!=nil || v["mail"]!=want {t.Fatal(w.Code,w.Body.String())}}
 check(1)
 if w:=request("POST","admin=1",fmt.Sprintf("{\"action\":\"seen\",\"id\":%q}",items[0].ID));w.Code!=204{t.Fatal(w.Code,w.Body.String())}
 check(0)
}

func TestBoardCatalogHTTP(t *testing.T) {
 store,err:=bbs.Open(t.TempDir())
 if err!=nil {t.Fatal(err)}
 h:=mailboxHandler(store)
 request:=func(method,body string)*httptest.ResponseRecorder {
  r:=httptest.NewRequest(method,"http://127.0.0.1/api/mailbox?admin=1",strings.NewReader(body))
  r.RemoteAddr="127.0.0.1:1234"
  r.Header.Set("Content-Type","application/json")
  w:=httptest.NewRecorder()
  h.ServeHTTP(w,r)
  return w
 }
 if w:=request("POST",`{"action":"create-board","board":"ALL"}`);w.Code!=204 {t.Fatal(w.Code,w.Body.String())}
 if w:=request("POST",`{"action":"create-board","board":"XYZ"}`);w.Code!=204 {t.Fatal(w.Code,w.Body.String())}
 if w:=request("POST",`{"action":"post","board":"ALL","subject":"Neue Benutzer – Grüße","text":"Willkommen!"}`);w.Code!=204 {t.Fatal(w.Code,w.Body.String())}
 if w:=request("POST",`{"action":"delete-board","board":"ALL"}`);w.Code!=400 {t.Fatal(w.Code,w.Body.String())}
 w:=request("GET","")
 var snap struct {Boards []string `json:"boards"`;Posts []bbs.Post `json:"posts"`}
 if w.Code!=200 || json.Unmarshal(w.Body.Bytes(),&snap)!=nil || strings.Join(snap.Boards,",")!="ALL,XYZ" || len(snap.Posts)!=1 {t.Fatal(w.Code,w.Body.String())}
}
