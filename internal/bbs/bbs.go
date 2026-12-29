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
type Session struct { store *Store; peer string; pending *upload; interactive bool; draft *mailDraft; direct *upload }
func NewSession(s *Store, peer string) *Session {
 return &Session{store:s,peer:strings.ToUpper(peer)}
}

// Handle accepts exactly one printable command per AX.25 information frame.
// Unrelated chat is ignored. Every reply fits within a normal packet payload.
func (s *Session) Handle(raw string) (string,bool) {
 line := strings.TrimSpace(raw)
 if strings.HasPrefix(line,"FILE OK ") || strings.HasPrefix(line,"FILE ERR ") {return "",false}
 if line=="FILE" || strings.HasPrefix(line,"FILE ") {
  if !callRE.MatchString(s.peer) {return "FILE ERR invalid callsign",true}
  if len(line)>240 {return "FILE ERR command too long",true}
  for _,r:=range line {if r<32 || r>126 {return "FILE ERR ASCII commands only",true}}
  args:=strings.Fields(line)
  if len(args)==1 {return "FILE OK PUT <name> <size> <sha256> | DATA <offset> <hex> | END | ABORT",true}
  reply:=s.handleUpload(args,&s.direct)
  return strings.Replace(reply,"BBS ","FILE ",1),true
 }
 // Replies from another BBS must never become commands (reply loops).
 if strings.HasPrefix(line,"BBS OK ") || strings.HasPrefix(line,"BBS ERR ") || strings.HasPrefix(line,"BBS RadioDeck:") { return "",false }
 if line == "" {return "",false}
 if s.draft!=nil {return s.compose(line),true}
 if line == "BBS" {
  s.interactive=true
  if !callRE.MatchString(s.peer) {return "BBS ERR invalid callsign",true}
  if news,err:=s.store.Bulletin();err==nil && news!="" {
   return "BBS OK WELCOME NEWS: "+news+" | HELP for menu",true
  }
 } else if !strings.HasPrefix(line,"BBS ") {
  if !s.interactive { return "",false }
  line="BBS "+line
 }
 if !callRE.MatchString(s.peer) { return "BBS ERR invalid callsign",true }
 if len(line)>240 { return "BBS ERR command too long",true }
 for _,r := range line { if r<32 || r>126 { return "BBS ERR ASCII commands only",true } }
 args := strings.Fields(line)
 if len(args)==1 || (len(args)==2 && args[1]=="HELP") {
  return "BBS RadioDeck: HELP | INFO | PING | NEWS | MAIL [call] | LIST [n] | READ <id> [page] | BOARDS [n] | BOARD <name> [n] | BREAD <id> [page] | PUT <name> <size> <sha256> | DATA <offset> <hex> | END | ABORT | QUIT",true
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
 case "LIST":
  n:=1
  if len(args)>3 {return "BBS ERR use LIST [number]",true}
  if len(args)==3 {
   var err error
   n,err=strconv.Atoi(args[2])
   if err!=nil || n<1 {return "BBS ERR invalid list number",true}
  }
  items,err:=s.store.List()
  if err!=nil {return "BBS ERR mailbox unavailable",true}
  var addressed []Item
  for _,item:=range items {if item.To==s.peer && item.Name=="" {addressed=append(addressed,item)}}
  if len(addressed)==0 {return "BBS OK LIST no addressed messages",true}
  if n>len(addressed) {return "BBS ERR list number out of range",true}
  item:=addressed[n-1]
  return subjectReply(fmt.Sprintf("BBS OK LIST %d/%d ID %s FROM %s SUBJECT ",n,len(addressed),item.ID,item.From),item.Subject),true
 case "READ":
  if len(args)<3 || len(args)>4 {return "BBS ERR use READ <id> [page]",true}
  page:=1
  if len(args)==4 {n,e:=strconv.Atoi(args[3]);if e!=nil || n<1 {return "BBS ERR invalid page",true};page=n}
  items,err:=s.store.List()
  if err!=nil {return "BBS ERR mailbox unavailable",true}
  for _,item:=range items {
   if item.ID==args[2] && item.To==s.peer && item.Name=="" {return textPage("READ",item.Text,page),true}
  }
  return "BBS ERR message not found",true
 case "BOARDS", "BOARD", "BREAD":
  names,posts,err:=s.store.BoardSnapshot()
  if err!=nil {return "BBS ERR boards unavailable",true}
  if args[1]=="BREAD" {
   if len(args)<3 || len(args)>4 {return "BBS ERR use BREAD <id> [page]",true}
   page:=1
   if len(args)==4 {page,err=strconv.Atoi(args[3]);if err!=nil || page<1 {return "BBS ERR invalid page",true}}
   for _,post:=range posts {if post.ID==args[2] {return postPage(post.Text,page),true}}
   return "BBS ERR post not found",true
  }
  index:=1
  if args[1]=="BOARDS" {
   if len(args)>3 {return "BBS ERR use BOARDS [number]",true}
   if len(args)==3 {index,err=strconv.Atoi(args[2])}
      if len(names)==0 {return "BBS OK BOARDS no public boards",true}
   if err!=nil || index<1 || index>len(names) {return "BBS ERR invalid board index",true}
   return fmt.Sprintf("BBS OK BOARDS %d/%d %s",index,len(names),names[index-1]),true
  }
  if len(args)<3 || len(args)>4 {return "BBS ERR use BOARD <name> [number]",true}
  if len(args)==4 {index,err=strconv.Atoi(args[3])}
  if boardIndex(names,strings.ToUpper(args[2]))<0 {return "BBS ERR board not found",true}
  var matching []Post
  for _,post:=range posts {if post.Board==strings.ToUpper(args[2]) {matching=append(matching,post)}}
  if len(matching)==0 {return "BBS OK BOARD no articles",true}
  if err!=nil || index<1 || index>len(matching) {return "BBS ERR invalid article index",true}
  post:=matching[index-1]
  return subjectReply(fmt.Sprintf("BBS OK BOARD %d/%d ID %s SUBJECT ",index,len(matching),post.ID),post.Subject),true
 case "PUT","DATA","END","ABORT":
  return s.handleUpload(args,&s.pending),true
 }
 return "BBS ERR unknown command; BBS HELP",true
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
  s.pending=nil
  return "BBS OK QUIT; back to chat"
 case "/EX":
  d:=s.draft
  if d.to=="" || d.subject=="" || d.body=="" {return "BBS ERR complete recipient, subject and message first"}
  if err:=s.store.SaveMessage(s.peer,d.to,d.subject,d.body);err!=nil {return "BBS ERR storage unavailable or full"}
  s.draft=nil
  return "BBS OK MAIL saved"
 }
 if strings.HasPrefix(line,"BBS ") {return "BBS ERR complete draft with /EX or /ABORT"}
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
