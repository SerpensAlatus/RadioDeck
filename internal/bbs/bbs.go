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
 Name string `json:"name,omitempty"`
 Text string `json:"text,omitempty"`
 Size int `json:"size,omitempty"`
 Time time.Time `json:"time"`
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
  if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") { continue }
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
func (s *Store) Publish(text string) error {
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
 return os.Rename(f.Name(),filepath.Join(s.dir,"notice.txt"))
}
func (s *Store) Bulletin() (string,error) {
 s.mu.Lock(); defer s.mu.Unlock()
 data,err:=os.ReadFile(filepath.Join(s.dir,"notice.txt"))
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
type Session struct { store *Store; peer string; pending *upload; interactive bool }
func NewSession(s *Store, peer string) *Session {
 return &Session{store:s,peer:strings.ToUpper(peer)}
}

// Handle accepts exactly one printable command per AX.25 information frame.
// Unrelated chat is ignored. Every reply fits within a normal packet payload.
func (s *Session) Handle(raw string) (string,bool) {
 line := strings.TrimSpace(raw)
 // Replies from another BBS must never become commands (reply loops).
 if strings.HasPrefix(line,"BBS OK ") || strings.HasPrefix(line,"BBS ERR ") || strings.HasPrefix(line,"BBS RadioDeck:") { return "",false }
 if line == "" {return "",false}
 if line == "BBS" {
  s.interactive=true
 } else if !strings.HasPrefix(line,"BBS ") {
  if !s.interactive { return "",false }
  line="BBS "+line
 }
 if !callRE.MatchString(s.peer) { return "BBS ERR invalid callsign",true }
 if len(line)>240 { return "BBS ERR command too long",true }
 for _,r := range line { if r<32 || r>126 { return "BBS ERR ASCII commands only",true } }
 args := strings.Fields(line)
 if len(args)==1 || (len(args)==2 && args[1]=="HELP") {
  return "BBS RadioDeck: HELP | INFO | PING | NEWS | MAIL <text> | PUT <name> <size> <sha256> | DATA <offset> <hex> | END | ABORT | QUIT",true
 }
 if len(args)<2 {return "BBS ERR empty command",true}
 switch args[1] {
 case "PING":
  if len(args)!=2 {return "BBS ERR PING takes no arguments",true}
  return "BBS OK PONG",true
 case "INFO":
  if len(args)!=2 {return "BBS ERR INFO takes no arguments",true}
  return "BBS OK INFO RadioDeck BBS v0.1; connected AX.25; max file 16384 bytes; public NEWS; type HELP",true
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
  msg := strings.Join(args[2:], " ")
  if msg=="" || len(msg)>200 { return "BBS ERR message length 1-200",true }
  if err:=s.store.save(Item{From:s.peer,Text:msg},nil); err!=nil { return "BBS ERR storage unavailable or full",true }
  return "BBS OK MAIL saved",true
 case "PUT":
  if len(args)!=5 || !nameRE.MatchString(args[2]) || strings.Contains(args[2],"..") { return "BBS ERR PUT name size sha256",true }
  n,err:=strconv.Atoi(args[3])
  digest,hexErr:=hex.DecodeString(args[4])
  if err!=nil || n<1 || n>MaxFile || hexErr!=nil || len(digest)!=32 { return "BBS ERR invalid size or SHA256",true }
  s.pending=&upload{name:args[2],size:n,digest:strings.ToLower(args[4])}
  return "BBS OK PUT 0",true
 case "DATA":
  if len(args)!=4 || s.pending==nil { return "BBS ERR no upload or invalid DATA",true }
  u:=s.pending
  offset,err:=strconv.Atoi(args[2])
  chunk,hexErr:=hex.DecodeString(args[3])
  if err!=nil || offset<0 || offset>u.size || hexErr!=nil || len(chunk)==0 || len(chunk)>MaxChunk || offset+len(chunk)>u.size { return "BBS ERR invalid DATA",true }
  if offset==len(u.data) { u.data=append(u.data,chunk...) } else if offset+len(chunk)>len(u.data) || string(u.data[offset:offset+len(chunk)])!=string(chunk) {
   return fmt.Sprintf("BBS ERR expected offset %d",len(u.data)),true
  }
  return fmt.Sprintf("BBS OK DATA %d",len(u.data)),true
 case "END":
  if len(args)!=2 || s.pending==nil { return "BBS ERR no upload",true }
  u:=s.pending
  if len(u.data)!=u.size || fmt.Sprintf("%x",sha256.Sum256(u.data))!=u.digest { return "BBS ERR size or SHA256 mismatch",true }
  if err:=s.store.save(Item{From:s.peer,Name:u.name,Size:u.size},u.data); err!=nil { return "BBS ERR storage unavailable or full",true }
  s.pending=nil
  return "BBS OK END saved",true
 case "ABORT":
  if len(args)!=2 { return "BBS ERR invalid ABORT",true }
  s.pending=nil
  return "BBS OK ABORT",true
 }
 return "BBS ERR unknown command; BBS HELP",true
}
