package bbs

import (
 "encoding/json"
 "fmt"
 "os"
 "path/filepath"
 "regexp"
 "sort"
 "strings"
 "unicode"
 "unicode/utf8"
 "bytes"
 "time"
)

const MaxPostBytes = 4096
const MaxMailChars = 4096
const MaxSubjectChars = 100
var boardRE=regexp.MustCompile(`^[A-Z0-9][A-Z0-9_-]{0,15}$`)
type Post struct {
 ID string `json:"id"`
 Board string `json:"board"`
 Subject string `json:"subject"`
 Text string `json:"text"`
 Time time.Time `json:"time"`
}

func (s *Store) SaveMessage(from,to,subject,text string) error {
 return s.saveMessage(from,to,subject,text,false)
}
func (s *Store) SaveOutgoingMessage(from,to,subject,text string) error {
 return s.saveMessage(from,to,subject,text,true)
}
func (s *Store) saveMessage(from,to,subject,text string, seen bool) error {
 from,to=strings.ToUpper(strings.TrimSpace(from)),strings.ToUpper(strings.TrimSpace(to))
 subject,text=strings.TrimSpace(subject),strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text,"\r\n","\n"),"\r","\n"))
 if !callRE.MatchString(from) || !callRE.MatchString(to) {return fmt.Errorf("invalid callsign")}
 if !validPostText(subject,MaxSubjectChars,false) {return fmt.Errorf("Betreff: 1-%d sichtbare Zeichen",MaxSubjectChars)}
 if !validPostText(text,MaxMailChars,true) {return fmt.Errorf("Nachricht: 1-%d Zeichen; keine Steuerzeichen",MaxMailChars)}
 return s.save(Item{From:from,To:to,Subject:subject,Text:text,Seen:seen},nil)
}
// Unread is a station-wide count; RF mail for any recipient is visible to sysop.
func (s *Store) Unread(local string) (mail, files int, err error) {
 items,err:=s.List()
 if err!=nil {return 0,0,err}
 for _,item:=range items {
  if item.Seen || strings.EqualFold(item.From,local) {continue}
  if item.Name!="" {files++} else {mail++}
 }
 return mail,files,nil
}
func (s *Store) MarkSeen(id string) error {
 s.mu.Lock();defer s.mu.Unlock()
 items,err:=s.list()
 if err!=nil {return err}
 for _,item:=range items {
  if item.ID!=id || !nameRE.MatchString(id) || !strings.HasPrefix(id,"item-") {continue}
  if item.Seen {return nil}
  item.Seen=true
  data,err:=json.Marshal(item)
  if err!=nil {return err}
  f,err:=os.CreateTemp(s.dir,"seen-")
  if err!=nil {return err}
  defer os.Remove(f.Name())
  _,err=f.Write(data)
  if closeErr:=f.Close();err==nil {err=closeErr}
  if err!=nil {return err}
  return os.Rename(f.Name(),filepath.Join(s.dir,id+".json"))
 }
 return os.ErrNotExist
}
func (s *Store) DeleteItem(id string) error {
 s.mu.Lock();defer s.mu.Unlock()
 items,err:=s.list()
 if err!=nil {return err}
 for _,item:=range items {
  if item.ID==id && nameRE.MatchString(id) && strings.HasPrefix(id,"item-") {
   if err:=os.Remove(filepath.Join(s.dir,id+".json"));err!=nil {return err}
   if item.Name!="" {if err:=os.Remove(filepath.Join(s.dir,id+".bin"));err!=nil && !os.IsNotExist(err){return err}}
   return nil
  }
 }
 return os.ErrNotExist
}
// Board catalog keeps empty boards and posts in one atomically replaced file.
// Legacy installations stored a bare array of posts in boards.json.
type boardCatalog struct {
 Boards []string `json:"boards"`
 Posts []Post `json:"posts"`
}
func (s *Store) catalog() (boardCatalog,error) {
 c:=boardCatalog{Boards:[]string{},Posts:[]Post{}}
 data,err:=os.ReadFile(filepath.Join(s.dir,"boards.json"))
 if os.IsNotExist(err) {return c,nil}
 if err!=nil {return c,err}
 data=bytes.TrimSpace(data)
 if len(data)>0 && data[0]=='[' {
  err=json.Unmarshal(data,&c.Posts)
 } else {err=json.Unmarshal(data,&c)}
 if err!=nil {return c,err}
 // Import board names from legacy records; never drop existing posts.
 seen:=map[string]bool{}
 for _,b:=range c.Boards {seen[b]=true}
 for _,p:=range c.Posts {if !seen[p.Board] {c.Boards=append(c.Boards,p.Board);seen[p.Board]=true}}
 if c.Boards==nil {c.Boards=[]string{}}
 if c.Posts==nil {c.Posts=[]Post{}}
 sort.Strings(c.Boards)
 return c,nil
}
func (s *Store) BoardSnapshot() ([]string,[]Post,error) {
 s.mu.Lock();defer s.mu.Unlock()
 c,err:=s.catalog()
 return c.Boards,c.Posts,err
}
func (s *Store) Posts() ([]Post,error) {
 _,posts,err:=s.BoardSnapshot()
 return posts,err
}
func (s *Store) writeCatalog(c boardCatalog) error {
 data,err:=json.Marshal(c)
 if err!=nil {return err}
 f,err:=os.CreateTemp(s.dir,"boards-")
 if err!=nil {return err}
 defer os.Remove(f.Name())
 _,err=f.Write(data)
 if closeErr:=f.Close();err==nil {err=closeErr}
 if err!=nil {return err}
 return os.Rename(f.Name(),filepath.Join(s.dir,"boards.json"))
}
func boardIndex(boards []string,name string) int {
 for i,b:=range boards {if b==name {return i}}
 return -1
}
func validBoard(name string) (string,error) {
 name=strings.ToUpper(strings.TrimSpace(name))
 if !boardRE.MatchString(name) {return "",fmt.Errorf("Boardname: 1-16 Buchstaben A-Z, Zahlen, Unterstriche oder Bindestriche")}
 return name,nil
}
func (s *Store) CreateBoard(name string) error {
 name,err:=validBoard(name)
 if err!=nil {return err}
 s.mu.Lock();defer s.mu.Unlock()
 c,err:=s.catalog()
 if err!=nil {return err}
 if boardIndex(c.Boards,name)>=0 {return fmt.Errorf("Board %s existiert bereits",name)}
 if len(c.Boards)>=100 {return fmt.Errorf("maximal 100 Boards")}
 c.Boards=append(c.Boards,name)
 return s.writeCatalog(c)
}
func (s *Store) DeleteBoard(name string) error {
 name,err:=validBoard(name)
 if err!=nil {return err}
 s.mu.Lock();defer s.mu.Unlock()
 c,err:=s.catalog()
 if err!=nil {return err}
 i:=boardIndex(c.Boards,name)
 if i<0 {return fmt.Errorf("Board %s nicht gefunden",name)}
 for _,p:=range c.Posts {if p.Board==name {return fmt.Errorf("Board %s enthält noch Beiträge; diese zuerst verschieben oder löschen",name)}}
 c.Boards=append(c.Boards[:i],c.Boards[i+1:]...)
 return s.writeCatalog(c)
}
func validPostText(text string,max int,multiline bool) bool {
 if text=="" || !utf8.ValidString(text) || utf8.RuneCountInString(text)>max {return false}
 for _,r:=range text {
  if unicode.IsPrint(r) || (multiline && (r=='\n' || r=='\t')) {continue}
  return false
 }
 return true
}
// Preserve Unicode in the web console, transliterate on the radio boundary.
// Legacy ASCII clients receive readable text; unsupported glyphs become '?'.
func radioText(text string) string {
 replacer:=strings.NewReplacer("ä","ae","ö","oe","ü","ue","Ä","Ae","Ö","Oe","Ü","Ue","ß","ss","–","-","—","-","„","\"","“","\"","”","\"","’","'","…","...","\n"," ","\t"," ")
 text=replacer.Replace(text)
 var out strings.Builder
 for _,r:=range text {if r>=32 && r<=126 {out.WriteRune(r)} else {out.WriteByte('?')}}
 return out.String()
}
func (s *Store) SavePost(post Post) error {
 name,err:=validBoard(post.Board)
 if err!=nil {return err}
 post.Board=name
 post.Subject=strings.TrimSpace(post.Subject)
 post.Text=strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(post.Text,"\r\n","\n"),"\r","\n"))
 if !validPostText(post.Subject,MaxSubjectChars,false) {return fmt.Errorf("Betreff: 1-%d sichtbare Zeichen",MaxSubjectChars)}
 if !validPostText(post.Text,MaxPostBytes,true) {return fmt.Errorf("Beitrag: 1-%d Zeichen; keine Steuerzeichen",MaxPostBytes)}
 s.mu.Lock();defer s.mu.Unlock()
 c,err:=s.catalog()
 if err!=nil {return err}
 post.Time=time.Now().UTC()
 if boardIndex(c.Boards,name)<0 {
  if len(c.Boards)>=100 {return fmt.Errorf("maximal 100 Boards")}
  // Compatible with existing API clients that create a board with a post.
  c.Boards=append(c.Boards,name)
 }
 if post.ID!="" {
  for i,p:=range c.Posts {
   if p.ID==post.ID {c.Posts[i]=post;return s.writeCatalog(c)}
  }
  return os.ErrNotExist
 }
 if len(c.Posts)>=100 {return fmt.Errorf("Speicher voll: maximal 100 Bulletins")}
 f,err:=os.CreateTemp(s.dir,"post-")
 if err!=nil {return err}
 post.ID=filepath.Base(f.Name())
 f.Close()
 defer os.Remove(f.Name())
 c.Posts=append(c.Posts,post)
 return s.writeCatalog(c)
}
func (s *Store) DeletePost(id string) error {
 s.mu.Lock();defer s.mu.Unlock()
 c,err:=s.catalog()
 if err!=nil {return err}
 for i,p:=range c.Posts {
  if p.ID==id {c.Posts=append(c.Posts[:i],c.Posts[i+1:]...);return s.writeCatalog(c)}
 }
 return os.ErrNotExist
}
