// Package bbs provides an opt-in, local packet mailbox with bounded uploads.
package bbs

import (
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "fmt"
 "os"
 "path/filepath"
 "regexp"
 "strconv"
 "strings"
 "sync"
 "time"
)

const MaxFile = 16 * 1024
const MaxItems = 100
const MaxChunk = 80

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
var callRE = regexp.MustCompile(`^[A-Z0-9]{1,6}(-([0-9]|1[0-5]))?$`)

type Item struct {
 ID string `json:"id"`
 From string `json:"from"`
 To string `json:"to,omitempty"`
 Subject string `json:"subject,omitempty"`
 Name string `json:"name,omitempty"`
 Text string `json:"text,omitempty"`
 Size int `json:"size,omitempty"`
 Time time.Time `json:"time"`
 Seen bool `json:"seen,omitempty"`
}

type Store struct {
 mu sync.Mutex
 dir string
}

func Open(dir string) (*Store, error) {
 if err := os.MkdirAll(dir, 0700); err != nil { return nil, err }
 return &Store{dir: dir}, nil
}

func (s *Store) list() ([]Item,error) {
 entries, err := os.ReadDir(s.dir)
 if err != nil { return nil, err }
 out := []Item{}
 for _, e := range entries {
  if e.IsDir() || !strings.HasPrefix(e.Name(),"item-") || !strings.HasSuffix(e.Name(), ".json") { continue }
  b, err := os.ReadFile(filepath.Join(s.dir,e.Name()))
  if err != nil { return nil, err }
  var item Item
  if err := json.Unmarshal(b,&item); err != nil { return nil,err }
  out = append(out,item)
 }
 return out,nil
}
func (s *Store) List() ([]Item,error) {
 s.mu.Lock(); defer s.mu.Unlock()
 return s.list()
}

// ReadFile returns the attachment for a known record, never a caller path.
func (s *Store) ReadFile(id string) (Item,[]byte,error) {
 s.mu.Lock(); defer s.mu.Unlock()
 items,err := s.list()
 if err != nil { return Item{},nil,err }
 for _,item := range items {
  if item.ID == id && item.Name != "" && nameRE.MatchString(id) {
   data,err := os.ReadFile(filepath.Join(s.dir,id+".bin"))
   return item,data,err
  }
 }
 return Item{},nil,os.ErrNotExist
}
func (s *Store) save(item Item, data []byte) error {
 s.mu.Lock(); defer s.mu.Unlock()
 items,err := s.list()
 if err != nil { return err }
 if len(items) >= MaxItems { return fmt.Errorf("mailbox full") }
 f,err := os.CreateTemp(s.dir,"item-")
 if err != nil { return err }
 defer os.Remove(f.Name())
 item.ID = filepath.Base(f.Name())
 item.Time = time.Now().UTC()
 if item.Name != "" {
  if err := os.WriteFile(filepath.Join(s.dir,item.ID+".bin"),data,0600); err != nil { f.Close(); return err }
 }
 b,err := json.Marshal(item)
 if err == nil { _,err = f.Write(b) }
 if closeErr := f.Close(); err == nil { err = closeErr }
 if err == nil { err = os.Rename(f.Name(),filepath.Join(s.dir,item.ID+".json")) }
 if err != nil && item.Name != "" { os.Remove(filepath.Join(s.dir,item.ID+".bin")) }
 return err
}

// Publish updates the station's explicitly public bulletin. It is not
// a remote command and cannot be changed from the RF interface.
func (s *Store) Publish(text string) error { return s.writePublic("notice.txt",text) }
func (s *Store) PublishInfo(text string) error { return s.writePublic("info.txt",text) }
func (s *Store) writePublic(name,text string) error {
 text = strings.TrimSpace(text)
 if len(text)>200 { return fmt.Errorf("bulletin exceeds 200 ASCII characters") }
 for _,r:=range text { if r<32 || r>126 {return fmt.Errorf("bulletin must be printable ASCII")} }
 s.mu.Lock(); defer s.mu.Unlock()
 f,err:=os.CreateTemp(s.dir,"notice-")
 if err!=nil {return err}
 defer os.Remove(f.Name())
 _,err=f.WriteString(text)
 if closeErr:=f.Close();err==nil {err=closeErr}
 if err!=nil {return err}
 return os.Rename(f.Name(),filepath.Join(s.dir,name))
}
func (s *Store) Bulletin() (string,error) {return s.readPublic("notice.txt")}
func (s *Store) Info() (string,error) {return s.readPublic("info.txt")}
func (s *Store) readPublic(name string) (string,error) {
 s.mu.Lock(); defer s.mu.Unlock()
 data,err:=os.ReadFile(filepath.Join(s.dir,name))
 if os.IsNotExist(err) {return "",nil}
 if err!=nil {return "",err}
 if len(data)>200 {return "",fmt.Errorf("stored bulletin too long")}
 for _,r:=range string(data) {if r<32 || r>126 {return "",fmt.Errorf("stored bulletin is not printable ASCII")}}
 return string(data),nil
}

type upload struct {
 name string
 size int
 digest string
 data []byte
}
// Session state is owned by a single radio connection worker.
type mailDraft struct {
 to,subject,body string
}
type Session struct { store *Store; peer string; pending *upload; interactive bool; draft *mailDraft; direct *upload; board string; readingID string; readingPublic bool; readingPage int; greeted bool }
func NewSession(s *Store, peer string) *Session {
 return &Session{store:s,peer:strings.ToUpper(peer)}
}

// Welcome is invoked once for a confirmed inbound AX.25 connection.
// Every frame is independently bounded, including a full configured NEWS.
func (s *Session) Welcome(local string) []string {
 if !callRE.MatchString(s.peer) {return nil}
 s.greeted=true
 result:=[]string{fmt.Sprintf("BBS OK WELCOME %s to RadioDeck %s! Type BBS to enter our packet mailbox and read boards or leave messages. Normal chat is also available. 73!",s.peer,local)}
 if news,err:=s.store.Bulletin();err==nil && news!="" {result=append(result,"BBS OK NEWS "+news)}
 return result
}
const mainMenu = "BBS OK MENU: BOARD (public boards) | INBOX (your mail) | MAIL <call> (write mail) | NEWS | INFO | LIST [n] | READ <n> | MORE | HELP FILE | QUIT (chat)"
func indexNumber(value string) (int,bool) {n,e:=strconv.Atoi(value);return n,e==nil&&n>0}
func boardPosts(posts []Post,name string) []Post {
 result:=[]Post{}
 for _,p:=range posts {if p.Board==name {result=append(result,p)}}
 return result
}
func (s *Session) personalItems() ([]Item,error) {
 items,err:=s.store.List()
 if err!=nil {return nil,err}
 result:=[]Item{}
 for _,item:=range items {if item.To==s.peer && item.Name=="" {result=append(result,item)}}
 return result,nil
}
func (s *Session) readRecord(public bool,id string,page int) string {
 if public {
  posts,err:=s.store.Posts()
  if err!=nil {return "BBS ERR boards unavailable"}
  for _,p:=range posts {if strings.EqualFold(p.ID,id) {
   reply:=postPage(p.Text,page)
   if strings.HasPrefix(reply,"BBS OK ") {s.readingID=p.ID;s.readingPublic=true;s.readingPage=page}
   return reply
  }}
  return "BBS ERR post not found"
 }
 items,err:=s.personalItems()
 if err!=nil {return "BBS ERR mailbox unavailable"}
 for _,item:=range items {if strings.EqualFold(item.ID,id) {
  reply:=textPage("READ",item.Text,page)
  if strings.HasPrefix(reply,"BBS OK ") {s.readingID=item.ID;s.readingPublic=false;s.readingPage=page}
  return reply
 }}
 return "BBS ERR message not found"
}

// Handle accepts exactly one printable command per AX.25 information frame.
// Unrelated chat is ignored. Every reply fits within a normal packet payload.
func (s *Session) Handle(raw string) (string,bool) {
 line := strings.TrimSpace(raw)
 upper:=strings.ToUpper(line)
 if strings.HasPrefix(upper,"FILE OK ") || strings.HasPrefix(upper,"FILE ERR ") {return "",false}
 if upper=="FILE" || strings.HasPrefix(upper,"FILE ") {
  if !callRE.MatchString(s.peer) {return "FILE ERR invalid callsign",true}
  if len(line)>240 {return "FILE ERR command too long",true}
  for _,r:=range line {if r<32 || r>126 {return "FILE ERR ASCII commands only",true}}
  args:=strings.Fields(line)
  if len(args)==1 {return "FILE OK PUT <name> <size> <sha256> | DATA <offset> <hex> | END | ABORT",true}
  args[1]=strings.ToUpper(args[1])
  reply:=s.handleUpload(args,&s.direct)
  return strings.Replace(reply,"BBS ","FILE ",1),true
 }
 // Replies from another BBS must never become commands (reply loops).
 if strings.HasPrefix(upper,"BBS OK ") || strings.HasPrefix(upper,"BBS ERR ") || strings.HasPrefix(upper,"BBS RADIODECK:") { return "",false }
 if line == "" {return "",false}
 if s.draft!=nil {return s.compose(line),true}
 if upper == "BBS" {
  s.interactive=true
  if !callRE.MatchString(s.peer) {return "BBS ERR invalid callsign",true}
  if s.greeted {return mainMenu,true}
  if news,err:=s.store.Bulletin();err==nil && news!="" {
   return "BBS OK WELCOME NEWS: "+news+" | HELP for menu",true
  }
 } else if !strings.HasPrefix(upper,"BBS ") {
  if !s.interactive { return "",false }
  line="BBS "+line
 }
 if !callRE.MatchString(s.peer) { return "BBS ERR invalid callsign",true }
 if len(line)>240 { return "BBS ERR command too long",true }
 for _,r := range line { if r<32 || r>126 { return "BBS ERR ASCII commands only",true } }
 args := strings.Fields(line)
 if len(args)==1 {return mainMenu,true}
 args[1]=strings.ToUpper(args[1])
 if args[1]=="HELP" || args[1]=="?" || args[1]=="MENU" {
  if len(args)==3 && strings.EqualFold(args[2],"FILE") {return "BBS OK FILE: PUT <name> <size> <sha256> | DATA <offset> <hex> | END | ABORT",true}
  if s.board!="" {return "BBS OK MENU BOARD "+s.board+": LIST [n] | READ <n> | MORE | BOARD (all boards) | INBOX | MAIL <call> | QUIT",true}
  return mainMenu,true
 }
 if len(args)<2 {return "BBS ERR empty command",true}
 switch args[1] {
 case "PING":
  if len(args)!=2 {return "BBS ERR PING takes no arguments",true}
  return "BBS OK PONG",true
 case "INFO":
  if len(args)!=2 {return "BBS ERR INFO takes no arguments",true}
  text,err:=s.store.Info()
  if err!=nil {return "BBS ERR info unavailable",true}
  if text=="" {text="RadioDeck BBS; no station description configured; type HELP"}
  return "BBS OK INFO "+text,true
 case "NEWS":
  if len(args)!=2 {return "BBS ERR NEWS takes no arguments",true}
  text,err:=s.store.Bulletin()
  if err!=nil {return "BBS ERR bulletin unavailable",true}
  if text=="" {return "BBS OK NEWS no bulletin",true}
  return "BBS OK NEWS "+text,true
 case "QUIT":
  if len(args)!=2 {return "BBS ERR QUIT takes no arguments",true}
  s.interactive=false
  s.board="";s.readingID=""
  s.pending=nil
  return "BBS OK QUIT; back to chat",true
 case "MAIL":
  if s.pending!=nil {return "BBS ERR finish or ABORT upload first",true}
  if len(args)>3 {return "BBS ERR use MAIL or MAIL <recipient>",true}
  if !s.interactive {s.interactive=true}
  if len(args)==3 {
   to:=strings.ToUpper(args[2])
   if !callRE.MatchString(to) {return "BBS ERR invalid recipient",true}
   s.draft=&mailDraft{to:to}
   return "BBS OK MAIL Subject:",true
  }
  s.draft=&mailDraft{}
  return "BBS OK MAIL To (callsign):",true
 case "INBOX":
  if len(args)!=2 {return "BBS ERR use INBOX",true}
  s.board="";s.readingID=""
  return s.listPersonal(1),true
 case "LIST":
  if len(args)>3 {return "BBS ERR use LIST [number] or LIST <board>",true}
  n:=1
  if len(args)==3 {
   if index,ok:=indexNumber(args[2]);ok {n=index} else {
    return s.selectBoard(args[2],1),true
   }
  }
  if s.board!="" {return s.listBoard(n),true}
  return s.listPersonal(n),true
 case "READ","BREAD":
  if len(args)<3 || len(args)>4 {return "BBS ERR use READ <number> [page]",true}
  page:=1
  if len(args)==4 {n,ok:=indexNumber(args[3]);if !ok {return "BBS ERR invalid page",true};page=n}
  public:=args[1]=="BREAD"
  id:=args[2]
  if n,ok:=indexNumber(id);ok {
   if s.board!="" {
    posts,err:=s.store.Posts()
    if err!=nil {return "BBS ERR boards unavailable",true}
    matching:=boardPosts(posts,s.board)
    if n>len(matching) {return "BBS ERR no such article; LIST",true}
    id=matching[n-1].ID;public=true
   } else if public {return "BBS ERR select a board first: BOARD",true
   } else {
    items,err:=s.personalItems()
    if err!=nil {return "BBS ERR mailbox unavailable",true}
    if n>len(items) {return "BBS ERR no such message; INBOX",true}
    id=items[n-1].ID
   }
  }
  // Existing explicit post IDs work with READ and BREAD.
  if strings.HasPrefix(strings.ToLower(id),"post-") {public=true}
  return s.readRecord(public,id,page),true
 case "MORE","NEXT","N":
  if s.readingID=="" {return "BBS ERR first READ a message or article",true}
  reply:=s.readRecord(s.readingPublic,s.readingID,s.readingPage+1)
  if reply=="BBS ERR page out of range" {return "BBS OK END of text | LIST for entries | BOARD for all boards",true}
  return reply,true
 case "BOARDS": // Legacy spelling; keep existing syntax for older clients.
  if len(args)>3 {return "BBS ERR use BOARD or BOARD /<page>",true}
  page:=1
  if len(args)==3 {n,ok:=indexNumber(args[2]);if !ok {return "BBS ERR invalid board page",true};page=n}
  return s.showBoards(page,true),true
 case "BOARD":
  if len(args)==2 {return s.showBoards(1,false),true}
  if len(args)==3 && strings.HasPrefix(args[2],"/") {
   page,ok:=indexNumber(strings.TrimPrefix(args[2],"/"));if !ok {return "BBS ERR invalid board page",true}
   return s.showBoards(page,false),true
  }
  if len(args)>4 {return "BBS ERR use BOARD or BOARD <name/number>",true}
  n:=1
  if len(args)==4 {index,ok:=indexNumber(args[3]);if !ok {return "BBS ERR invalid article number",true};n=index}
  return s.selectBoard(args[2],n),true
 case "PUT","DATA","END","ABORT":
  return s.handleUpload(args,&s.pending),true
 }
 return "BBS ERR unknown command; HELP for menu",true
}


// BOARD without an argument shows the catalog; BOARD <name/number> opens one.
// BOARDS remains a legacy alias, including its original reply prefix.
func (s *Session) showBoards(page int,legacy bool) string {
 names,_,err:=s.store.BoardSnapshot()
 if err!=nil {return "BBS ERR boards unavailable"}
 prefix:="BBS OK BOARD DIRECTORY"
 if legacy {prefix="BBS OK BOARDS"}
 if len(names)==0 {s.board="";s.readingID="";return prefix+" no public boards"}
 const perPage=6
 pages:=(len(names)+perPage-1)/perPage
 if page<1 || page>pages {return "BBS ERR board page out of range"}
 s.board="";s.readingID=""
 start:=(page-1)*perPage
 end:=min(start+perPage,len(names))
 entries:=[]string{}
 for i:=start;i<end;i++ {entries=append(entries,fmt.Sprintf("%d %s",i+1,names[i]))}
 suffix:=" | BOARD <number/name>"
 if !legacy {suffix=" | Type BOARD <number/name> to open"}
 if page<pages {suffix+=fmt.Sprintf(" | BOARD /%d",page+1)}
 return fmt.Sprintf("%s %d/%d: %s%s",prefix,page,pages,strings.Join(entries," | "),suffix)
}

// Numbered lists are scoped to either the selected public board or the inbox.
func (s *Session) selectBoard(name string,n int) string {
 names,_,err:=s.store.BoardSnapshot()
 if err!=nil {return "BBS ERR boards unavailable"}
 if i,ok:=indexNumber(name);ok {
  if i>len(names) {return "BBS ERR no such board; BOARD"}
  name=names[i-1]
 }
 name=strings.ToUpper(name)
 if boardIndex(names,name)<0 {return "BBS ERR board not found; BOARD"}
 s.board=name;s.readingID=""
 return s.listBoard(n)
}
func (s *Session) listBoard(n int) string {
 posts,err:=s.store.Posts()
 if err!=nil {return "BBS ERR boards unavailable"}
 matching:=boardPosts(posts,s.board)
 if len(matching)==0 {return "BBS OK BOARD "+s.board+" is empty | BOARD for all boards"}
 if n>len(matching) || n<1 {return "BBS ERR no such article; LIST"}
 p:=matching[n-1]
 suffix:=fmt.Sprintf(" | READ %d; MORE for pages",n)
 if n<len(matching) {suffix+=fmt.Sprintf(" | LIST %d",n+1)}
 return subjectReplyWithHint(fmt.Sprintf("BBS OK BOARD %s %d/%d SUBJECT ",s.board,n,len(matching)),p.Subject,suffix)
}
func (s *Session) listPersonal(n int) string {
 items,err:=s.personalItems()
 if err!=nil {return "BBS ERR mailbox unavailable"}
 if len(items)==0 {return "BBS OK LIST no addressed messages"}
 if n>len(items)||n<1 {return "BBS ERR list number out of range; INBOX"}
 item:=items[n-1]
 suffix:=fmt.Sprintf(" | READ %d; MORE for pages",n)
 if n<len(items) {suffix+=fmt.Sprintf(" | LIST %d",n+1)}
 return subjectReplyWithHint(fmt.Sprintf("BBS OK LIST %d/%d ID %s FROM %s SUBJECT ",n,len(items),item.ID,item.From),item.Subject,suffix)
}
func subjectReplyWithHint(prefix,subject,hint string) string {
 text:=radioText(subject)
 if limit:=240-len(prefix)-len(hint);len(text)>limit {text=text[:limit-3]+"..."}
 return prefix+text+hint
}

// Keep each reply within the 240-byte host-frame limit. Short legacy replies
// retain their exact format; longer posts can be fetched a page at a time.
func subjectReply(prefix,subject string) string {
 text:=radioText(subject)
 if limit:=240-len(prefix);len(text)>limit {text=text[:limit-3]+"..."}
 return prefix+text
}
func postPage(text string,page int) string {return textPage("BREAD",text,page)}
func textPage(command,text string,page int) string {
 text=radioText(text)
 const width=190
 if len(text)<=200 {
  if page!=1 {return "BBS ERR page out of range"}
  return "BBS OK "+command+" "+text
 }
 total:=(len(text)+width-1)/width
 if page<1 || page>total {return "BBS ERR page out of range"}
 start:=(page-1)*width
 end:=min(start+width,len(text))
 return fmt.Sprintf("BBS OK %s %d/%d %s",command,page,total,text[start:end])
}

// compose is the per-link, in-memory mail editor. Only /EX commits a message.
func (s *Session) compose(line string) string {
 switch strings.ToUpper(line) {
 case "/ABORT","BBS ABORT","ABORT":
  s.draft=nil
  return "BBS OK MAIL cancelled"
 case "BBS QUIT":
  s.draft=nil
  s.interactive=false
  s.board="";s.readingID=""
  s.pending=nil
  return "BBS OK QUIT; back to chat"
 case "/EX":
  d:=s.draft
  if d.to=="" || d.subject=="" || d.body=="" {return "BBS ERR complete recipient, subject and message first"}
  if err:=s.store.SaveMessage(s.peer,d.to,d.subject,d.body);err!=nil {return "BBS ERR storage unavailable or full"}
  s.draft=nil
  return "BBS OK MAIL saved"
 }
 if strings.HasPrefix(strings.ToUpper(line),"BBS ") {return "BBS ERR complete draft with /EX or /ABORT"}
 if len(line)>240 {return "BBS ERR line max 240 characters"}
 for _,r:=range line {if r<32 || r>126 {return "BBS ERR ASCII text only"}}
 d:=s.draft
 if d.to=="" {
  to:=strings.ToUpper(line)
  if !callRE.MatchString(to) {return "BBS ERR invalid recipient; enter callsign"}
  d.to=to
  return "BBS OK MAIL Subject:"
 }
 if d.subject=="" {
  if len(line)>MaxSubjectChars {return fmt.Sprintf("BBS ERR subject max %d characters",MaxSubjectChars)}
  d.subject=line
  return fmt.Sprintf("BBS OK MAIL Enter text; /EX to save, /ABORT to cancel (%d chars total)",MaxMailChars)
 }
 body:=line
 if d.body!="" {body=d.body+" "+line}
 if len(body)>MaxMailChars {return fmt.Sprintf("BBS ERR message max %d chars; /EX or /ABORT",MaxMailChars)}
 d.body=body
 return fmt.Sprintf("BBS OK MAIL %d/%d chars; /EX to save, /ABORT to cancel",len(body),MaxMailChars)
}


// handleUpload is shared by the BBS and direct FILE service, with independent
// session state. The latter does not enter or alter BBS interactive mode.
func (s *Session) handleUpload(args []string,pending **upload) string {
 switch args[1] {
 case "PUT":
  if len(args)!=5 || !nameRE.MatchString(args[2]) || strings.Contains(args[2],"..") { return "BBS ERR PUT name size sha256" }
  n,err:=strconv.Atoi(args[3])
  digest,hexErr:=hex.DecodeString(args[4])
  if err!=nil || n<1 || n>MaxFile || hexErr!=nil || len(digest)!=32 { return "BBS ERR invalid size or SHA256" }
  *pending=&upload{name:args[2],size:n,digest:strings.ToLower(args[4])}
  return "BBS OK PUT 0"
 case "DATA":
  if len(args)!=4 || *pending==nil { return "BBS ERR no upload or invalid DATA" }
  u:=*pending
  offset,err:=strconv.Atoi(args[2])
  chunk,hexErr:=hex.DecodeString(args[3])
  if err!=nil || offset<0 || offset>u.size || hexErr!=nil || len(chunk)==0 || len(chunk)>MaxChunk || offset+len(chunk)>u.size { return "BBS ERR invalid DATA" }
  if offset==len(u.data) { u.data=append(u.data,chunk...) } else if offset+len(chunk)>len(u.data) || string(u.data[offset:offset+len(chunk)])!=string(chunk) {
   return fmt.Sprintf("BBS ERR expected offset %d",len(u.data))
  }
  return fmt.Sprintf("BBS OK DATA %d",len(u.data))
 case "END":
  if len(args)!=2 || *pending==nil { return "BBS ERR no upload" }
  u:=*pending
  if len(u.data)!=u.size || fmt.Sprintf("%x",sha256.Sum256(u.data))!=u.digest { return "BBS ERR size or SHA256 mismatch" }
  if err:=s.store.save(Item{From:s.peer,Name:u.name,Size:u.size},u.data); err!=nil { return "BBS ERR storage unavailable or full" }
  *pending=nil
  return "BBS OK END saved"
 case "ABORT":
  if len(args)!=2 { return "BBS ERR invalid ABORT" }
  *pending=nil
  return "BBS OK ABORT"
 }
 return "BBS ERR unknown transfer command"
}
