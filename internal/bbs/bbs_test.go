package bbs

import (
 "crypto/sha256"
 "fmt"
 "os"
 "path/filepath"
 "strings"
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
 check("BBS MAIL Hello station","BBS ERR use MAIL or MAIL <recipient>")
 check("BBS MAIL","BBS OK MAIL To (callsign):")
 check("DG2GSV","BBS OK MAIL Subject:")
 check("Test","BBS OK MAIL Enter text; /EX to save, /ABORT to cancel (4096 chars total)")
 check("Hello station","BBS OK MAIL 13/4096 chars; /EX to save, /ABORT to cancel")
 if items,err:=store.List();err!=nil || len(items)!=0 {t.Fatal(items,err)}
 check("/EX","BBS OK MAIL saved")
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
  } else if item.From!="DG2GSV-4" || item.To!="DG2GSV" || item.Subject!="Test" || item.Text!="Hello station" {t.Fatal(item)}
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
 if menu,ok:=peer.Handle("BBS");!ok || menu!="BBS OK WELCOME NEWS: Club test tonight | HELP for menu" {t.Fatal(menu)}
 for _,tc:=range []struct{command,want string}{
  {"PING","BBS OK PONG"},
  {"NEWS","BBS OK NEWS Club test tonight"},
  {"MAIL TEST-2","BBS OK MAIL Subject:"},
  {"Subject","BBS OK MAIL Enter text; /EX to save, /ABORT to cancel (4096 chars total)"},
  {"Hello","BBS OK MAIL 5/4096 chars; /EX to save, /ABORT to cancel"},
  {"/EX","BBS OK MAIL saved"},
  {"QUIT","BBS OK QUIT; back to chat"},
 } {
  if answer,ok:=peer.Handle(tc.command);!ok || answer!=tc.want {t.Fatal(tc.command,answer)}
 }
 if _,ok:=peer.Handle("PING");ok {t.Fatal("BBS mode still active")}
 if got,_:=NewSession(store,"TEST-2").Handle("BBS NEWS");got!="BBS OK NEWS Club test tonight"{t.Fatal(got)}
}

func TestBoardsAndAddressedMail(t *testing.T) {
 store,err:=Open(t.TempDir())
 if err!=nil {t.Fatal(err)}
 if err:=store.SaveMessage("TEST-1","TEST-2","Reply","Hello");err!=nil {t.Fatal(err)}
 items,err:=store.List()
 if err!=nil || len(items)!=1 {t.Fatal(items,err)}
 id:=items[0].ID
 if got,_:=NewSession(store,"TEST-3").Handle("BBS READ "+id);got!="BBS ERR message not found" {t.Fatal(got)}
 if got,_:=NewSession(store,"TEST-2").Handle("BBS READ "+id);got!="BBS OK READ Hello" {t.Fatal(got)}
 if err:=store.SavePost(Post{Board:"GENERAL",Subject:"Meeting",Text:"Club evening"});err!=nil {t.Fatal(err)}
 posts,err:=store.Posts()
 if err!=nil || len(posts)!=1 {t.Fatal(posts,err)}
 peer:=NewSession(store,"TEST-3")
 if got,_:=peer.Handle("BBS BOARDS");got!="BBS OK BOARDS 1/1: 1 GENERAL | BOARD <number/name>" {t.Fatal(got)}
 if got,_:=peer.Handle("BBS BREAD "+posts[0].ID);got!="BBS OK BREAD Club evening" {t.Fatal(got)}
 if err:=store.PublishInfo("Test station");err!=nil {t.Fatal(err)}
 if got,_:=peer.Handle("BBS INFO");got!="BBS OK INFO Test station" {t.Fatal(got)}
 if err:=store.DeletePost(posts[0].ID);err!=nil {t.Fatal(err)}
 if got,_:=peer.Handle("BBS BOARDS");got!="BBS OK BOARDS 1/1: 1 GENERAL | BOARD <number/name>" {t.Fatal(got)}
 if err:=store.DeleteItem(id);err!=nil {t.Fatal(err)}
 if records,_:=store.List();len(records)!=0 {t.Fatal(records)}
}

func TestDirectFileOutsideBBS(t *testing.T) {
 store,err:=Open(t.TempDir())
 if err!=nil {t.Fatal(err)}
 peer:=NewSession(store,"TEST-1")
 for _,tc:=range []struct{command,want string}{
  {fmt.Sprintf("FILE PUT test.png 3 %x",sha256.Sum256([]byte("abc"))),"FILE OK PUT 0"},
  {"BBS DATA 0 616263","BBS ERR no upload or invalid DATA"},
  {"FILE DATA 0 616263","FILE OK DATA 3"},
  {"FILE END","FILE OK END saved"},
 } {
  if got,ok:=peer.Handle(tc.command);!ok || got!=tc.want {t.Fatal(tc.command,got)}
 }
 if _,ok:=peer.Handle("ordinary chat");ok {t.Fatal("direct transfer entered BBS mode")}
 if _,ok:=peer.Handle("FILE OK END saved");ok {t.Fatal("reply loop")}
 items,err:=store.List()
 if err!=nil || len(items)!=1 || items[0].Name!="test.png" {t.Fatal(items,err)}
}

func TestLongBulletinPages(t *testing.T) {
 store,err:=Open(t.TempDir())
 if err!=nil {t.Fatal(err)}
 body:=strings.Repeat("1234567890",400)
 if err:=store.SavePost(Post{Board:"ALL",Subject:"Fuer neue Benutzer",Text:body});err!=nil {t.Fatal(err)}
 posts,_:=store.Posts()
 peer:=NewSession(store,"TEST-1")
 var complete strings.Builder
 for i:=1;i<=22;i++ {
  answer,ok:=peer.Handle(fmt.Sprintf("BBS BREAD %s %d",posts[0].ID,i))
  prefix:=fmt.Sprintf("BBS OK BREAD %d/22 ",i)
  if !ok || !strings.HasPrefix(answer,prefix) || len(answer)>240 {t.Fatal(answer)}
  complete.WriteString(strings.TrimPrefix(answer,prefix))
 }
 if complete.String()!=body {t.Fatal("paging lost content")}
 if answer,_:=peer.Handle("BBS BREAD "+posts[0].ID+" 23");answer!="BBS ERR page out of range" {t.Fatal(answer)}
 if err:=store.SavePost(Post{Board:"ALL",Subject:"Grüße",Text:"Willkommen!\nFür alle."});err!=nil {t.Fatal(err)}
 if err:=store.SavePost(Post{Board:"ALL",Subject:"Too long",Text:strings.Repeat("x",MaxPostBytes+1)});err==nil{t.Fatal("oversized post accepted")}
}

func TestUnreadPersists(t *testing.T) {
 dir:=t.TempDir()
 store,err:=Open(dir)
 if err!=nil {t.Fatal(err)}
 if err:=store.SaveMessage("TEST-1","TEST","Hello","From RF");err!=nil {t.Fatal(err)}
 if err:=store.SaveOutgoingMessage("TEST","TEST-2","Reply","From sysop");err!=nil {t.Fatal(err)}
 if err:=store.save(Item{From:"TEST-1",Name:"a.txt",Size:1},[]byte("a"));err!=nil {t.Fatal(err)}
 check:=func(s *Store,wantMail,wantFiles int){t.Helper();m,f,e:=s.Unread("TEST");if e!=nil || m!=wantMail || f!=wantFiles {t.Fatal(m,f,e)}}
 check(store,1,1)
 items,_:=store.List()
 for _,item:=range items {if item.From=="TEST-1" && item.Name=="" {if e:=store.MarkSeen(item.ID);e!=nil{t.Fatal(e)}}}
 reopened,err:=Open(dir)
 if err!=nil {t.Fatal(err)}
 check(reopened,0,1)
}

func TestIndependentBoardsAndMigration(t *testing.T) {
 dir:=t.TempDir()
 // Existing alpha catalog format.
 legacy:=`[{"id":"post-legacy","board":"OLD","subject":"Old","text":"Keep me"}]`
 if err:=os.WriteFile(filepath.Join(dir,"boards.json"),[]byte(legacy),0600);err!=nil {t.Fatal(err)}
 s,err:=Open(dir)
 if err!=nil {t.Fatal(err)}
 for _,name:=range []string{"all","XYZ"} {if err:=s.CreateBoard(name);err!=nil {t.Fatal(err)}}
 if err:=s.CreateBoard("ALL");err==nil {t.Fatal("duplicate board")}
 if err:=s.SavePost(Post{Board:"ALL",Subject:"Neue Benutzer – Grüße",Text:"Willkommen!\nFür alle Funkamateure."});err!=nil {t.Fatal(err)}
 s,err=Open(dir)
 if err!=nil {t.Fatal(err)}
 names,posts,err:=s.BoardSnapshot()
 if err!=nil || strings.Join(names,",")!="ALL,OLD,XYZ" || len(posts)!=2 || posts[0].ID!="post-legacy" || posts[1].Subject!="Neue Benutzer – Grüße" {t.Fatal(names,posts,err)}
 if err:=s.DeleteBoard("ALL");err==nil {t.Fatal("nonempty board deleted")}
 if err:=s.DeletePost(posts[1].ID);err!=nil {t.Fatal(err)}
 peer:=NewSession(s,"TEST-1")
 if r,_:=peer.Handle("BBS BOARD ALL");r!="BBS OK BOARD ALL is empty | BOARD for all boards" {t.Fatal(r)}
 if r,_:=peer.Handle("BBS BOARDS");r!="BBS OK BOARDS 1/1: 1 ALL | 2 OLD | 3 XYZ | BOARD <number/name>" {t.Fatal(r)}
 if err:=s.DeleteBoard("ALL");err!=nil {t.Fatal(err)}
 names,posts,err=s.BoardSnapshot()
 if err!=nil || strings.Join(names,",")!="OLD,XYZ" || len(posts)!=1 {t.Fatal(names,posts,err)}
}

func TestLongPrivateMessagePaging(t *testing.T) {
 store,err:=Open(t.TempDir())
 if err!=nil {t.Fatal(err)}
 subject:=strings.Repeat("S",100)
 body:=strings.Repeat("0123456789",409)+"123456"
 if err:=store.SaveOutgoingMessage("TEST","TEST-2",subject,body);err!=nil {t.Fatal(err)}
 items,_:=store.List()
 id:=items[0].ID
 peer:=NewSession(store,"TEST-2")
 if r,_:=peer.Handle("BBS LIST");!strings.Contains(r,subject)||len(r)>240{t.Fatal(r)}
 var got strings.Builder
 for i:=1;i<=22;i++ {
  answer,_:=peer.Handle(fmt.Sprintf("BBS READ %s %d",id,i))
  prefix:=fmt.Sprintf("BBS OK READ %d/22 ",i)
  if !strings.HasPrefix(answer,prefix)||len(answer)>240 {t.Fatal(answer)}
  got.WriteString(strings.TrimPrefix(answer,prefix))
 }
 if got.String()!=body {t.Fatal("message body lost")}
 if r,_:=NewSession(store,"TEST-3").Handle("BBS READ "+id+" 2");r!="BBS ERR message not found"{t.Fatal(r)}
 if err:=store.SaveMessage("TEST","TEST-2","Grüße – Test","Hallo,\nfür dich.");err!=nil{t.Fatal(err)}
 if err:=store.SaveMessage("TEST","TEST-2",strings.Repeat("x",101),"Test");err==nil{t.Fatal("oversized subject")}
 if err:=store.SaveMessage("TEST","TEST-2","Test",strings.Repeat("x",4097));err==nil{t.Fatal("oversized body")}
}

func TestIncomingWelcomeAndGuidedNavigation(t *testing.T) {
 store,err:=Open(t.TempDir())
 if err!=nil {t.Fatal(err)}
 if err:=store.Publish(strings.Repeat("X",200));err!=nil {t.Fatal(err)}
 for _,name:=range []string{"ALL","TECH","XYZ"} {if err:=store.CreateBoard(name);err!=nil {t.Fatal(err)}}
 body:=strings.Repeat("A",200)+"Last page."
 if err:=store.SavePost(Post{Board:"ALL",Subject:"Welcome",Text:body});err!=nil {t.Fatal(err)}
 if err:=store.SaveMessage("TEST","TEST-2","Personal","Hello from mail");err!=nil {t.Fatal(err)}
 peer:=NewSession(store,"TEST-2")
 welcome:=peer.Welcome("TEST")
 if len(welcome)!=2 || !strings.Contains(welcome[0],"WELCOME TEST-2") || !strings.Contains(welcome[0],"Type BBS") || !strings.Contains(welcome[1],strings.Repeat("X",200)) {t.Fatal(welcome)}
 for _,frame:=range welcome {if len(frame)>240 {t.Fatal("oversized welcome",frame)}}
 check:=func(cmd,contains string){t.Helper();r,ok:=peer.Handle(cmd);if !ok || !strings.Contains(r,contains) || len(r)>240 {t.Fatal(cmd,r,ok)}}
 if _,ok:=peer.Handle("Hello from chat");ok {t.Fatal("greeting consumed chat")}
 check("bBs","BOARD (public boards)")
 check("hElP","BOARD (public boards)")
 check("bOaRd","1 ALL | 2 TECH | 3 XYZ")
 check("board aLl","BOARD ALL 1/1 SUBJECT Welcome | READ 1")
 check("read 1","BBS OK BREAD 1/2 ")
 check("more","BBS OK BREAD 2/2 AAAAAAAAAALast page.")
 check("n","END of text")
 check("bOaRd 2","BOARD TECH is empty")
 check("inbox","READ 1")
 check("read 1","BBS OK READ Hello from mail")
 check("quit","back to chat")
 if _,ok:=peer.Handle("hello");ok {t.Fatal("ordinary chat consumed")}
}

func TestCaseInsensitiveBoardAndMailCommands(t *testing.T) {
 store,err:=Open(t.TempDir())
 if err!=nil {t.Fatal(err)}
 for i:=1;i<=8;i++ {if err:=store.CreateBoard(fmt.Sprintf("TEST%d",i));err!=nil {t.Fatal(err)}}
 if err:=store.SavePost(Post{Board:"TEST7",Subject:"Mixed Case",Text:"Keep My Case"});err!=nil {t.Fatal(err)}
 posts,err:=store.Posts()
 if err!=nil || len(posts)!=1 {t.Fatal(posts,err)}
 peer:=NewSession(store,"TEST-1")
 check:=func(command,want string){t.Helper();r,ok:=peer.Handle(command);if !ok || !strings.Contains(r,want) || len(r)>240 {t.Fatal(command,r,ok)}}
 check("bBs","BOARD (public boards)")
 check("board","BOARD /2")
 check("BoArD /2","7 TEST7 | 8 TEST8")
 check("board 7","SUBJECT Mixed Case")
 check("rEaD 1","Keep My Case")
 check("read "+strings.ToUpper(posts[0].ID),"Keep My Case")
 check("board","BOARD DIRECTORY")
 if peer.board!="" || peer.readingID!="" {t.Fatal("directory retained selection")}
 check("boards 2","7 TEST7 | 8 TEST8")
 check("mail test-2","Subject:")
 check("My Subject","Enter text")
 check("bBs help","complete draft")
 check("MiXeD Message","/EX to save")
 check("/eX","MAIL saved")
 items,err:=store.List()
 if err!=nil || len(items)!=1 || items[0].Subject!="My Subject" || items[0].Text!="MiXeD Message" {t.Fatal(items,err)}
 other:=NewSession(store,"TEST-2")
 if reply,ok:=other.Handle("bBs rEaD "+strings.ToUpper(items[0].ID));!ok || !strings.Contains(reply,"MiXeD Message") {t.Fatal(reply,ok)}
 check("mAiL","To (callsign)")
 check("/aBoRt","cancelled")
 check("qUiT","back to chat")
}
