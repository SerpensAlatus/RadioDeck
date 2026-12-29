package bbs

import (
 "encoding/json"
 "fmt"
 "os"
 "path/filepath"
 "regexp"
 "sort"
 "strings"
 "time"
)

var boardRE=regexp.MustCompile(`^[A-Z0-9][A-Z0-9_-]{0,15}$`)
type Post struct {
 ID string `json:"id"`
 Board string `json:"board"`
 Subject string `json:"subject"`
 Text string `json:"text"`
 Time time.Time `json:"time"`
}

func printable(s string,max int) bool {
 if len(s)==0 || len(s)>max {return false}
 for _,r:=range s {if r<32 || r>126 {return false}}
 return true
}
func (s *Store) SaveMessage(from,to,subject,text string) error {
 from,to=strings.ToUpper(strings.TrimSpace(from)),strings.ToUpper(strings.TrimSpace(to))
 subject,text=strings.TrimSpace(subject),strings.TrimSpace(text)
 if !callRE.MatchString(from) || !callRE.MatchString(to) {return fmt.Errorf("invalid callsign")}
 if !printable(subject,60) || !printable(text,200) {return fmt.Errorf("subject 1-60 and text 1-200 printable ASCII characters")}
 return s.save(Item{From:from,To:to,Subject:subject,Text:text},nil)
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
func (s *Store) posts() ([]Post,error) {
 data,err:=os.ReadFile(filepath.Join(s.dir,"boards.json"))
 if os.IsNotExist(err) {return []Post{},nil}
 if err!=nil {return nil,err}
 posts:=[]Post{}
 if err:=json.Unmarshal(data,&posts);err!=nil {return nil,err}
 return posts,nil
}
func (s *Store) Posts() ([]Post,error) {
 s.mu.Lock();defer s.mu.Unlock()
 return s.posts()
}
func (s *Store) writePosts(posts []Post) error {
 data,err:=json.Marshal(posts)
 if err!=nil {return err}
 f,err:=os.CreateTemp(s.dir,"boards-")
 if err!=nil {return err}
 defer os.Remove(f.Name())
 _,err=f.Write(data)
 if closeErr:=f.Close();err==nil {err=closeErr}
 if err!=nil {return err}
 return os.Rename(f.Name(),filepath.Join(s.dir,"boards.json"))
}
func (s *Store) SavePost(post Post) error {
 post.Board=strings.ToUpper(strings.TrimSpace(post.Board))
 post.Subject,post.Text=strings.TrimSpace(post.Subject),strings.TrimSpace(post.Text)
 if !boardRE.MatchString(post.Board) || !printable(post.Subject,60) || !printable(post.Text,200) {return fmt.Errorf("board 1-16 A-Z/0-9/_/-, subject 1-60, text 1-200 printable ASCII")}
 s.mu.Lock();defer s.mu.Unlock()
 posts,err:=s.posts()
 if err!=nil {return err}
 post.Time=time.Now().UTC()
 if post.ID!="" {
  for i,p:=range posts {
   if p.ID==post.ID {posts[i]=post;return s.writePosts(posts)}
  }
  return os.ErrNotExist
 }
 if len(posts)>=100 {return fmt.Errorf("board storage full")}
 f,err:=os.CreateTemp(s.dir,"post-")
 if err!=nil {return err}
 post.ID=filepath.Base(f.Name())
 f.Close()
 defer os.Remove(f.Name())
 posts=append(posts,post)
 return s.writePosts(posts)
}
func (s *Store) DeletePost(id string) error {
 s.mu.Lock();defer s.mu.Unlock()
 posts,err:=s.posts()
 if err!=nil {return err}
 for i,p:=range posts {
  if p.ID==id {return s.writePosts(append(posts[:i],posts[i+1:]...))}
 }
 return os.ErrNotExist
}
func boardNames(posts []Post) []string {
 seen:=map[string]bool{}
 for _,p:=range posts {seen[p.Board]=true}
 names:=make([]string,0,len(seen))
 for n:=range seen {names=append(names,n)}
 sort.Strings(names)
 return names
}
