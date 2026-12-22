// Static diagnostics run in each official image, independent of installed tools.
package main

import (
 "context"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "fmt"
 "io"
 "net"
 "net/http"
 "os"
 "path/filepath"
 "strings"
 "time"
)
func emit(v any) { _ = json.NewEncoder(os.Stdout).Encode(v) }
func main() {
 if len(os.Args)<2 { os.Exit(2) }
 duration:=2500*time.Millisecond
 if os.Args[1]=="get" { duration=60*time.Second }
 ctx,cancel:=context.WithTimeout(context.Background(),duration);defer cancel()
 switch os.Args[1] {
 case "tcp":
  c,e:=(&net.Dialer{}).DialContext(ctx,"tcp",os.Args[2]);if e!=nil {emit(map[string]any{"reachable":false,"error":e.Error()});os.Exit(1)};c.Close();emit(map[string]any{"reachable":true})
 case "dns":
  r:=&net.Resolver{PreferGo:true}; names,e:=r.LookupIPAddr(ctx,os.Args[2]);emit(map[string]any{"addresses":names,"error":fmt.Sprint(e)});if e!=nil {os.Exit(1)}
 case "get","connect":
  method:="GET";if os.Args[1]=="connect" {method="CONNECT"}
  req,e:=http.NewRequestWithContext(ctx,method,os.Args[2],nil);if e!=nil {panic(e)}
  if method=="CONNECT" {req.Host="raw.githubusercontent.com:443"}
  client:=&http.Client{Transport:&http.Transport{Proxy:nil},CheckRedirect:func(r *http.Request,via []*http.Request)error{return http.ErrUseLastResponse}}
  res,e:=client.Do(req);if e!=nil {emit(map[string]any{"error":e.Error()});os.Exit(1)};defer res.Body.Close()
  body,e:=io.ReadAll(res.Body);if e!=nil {panic(e)};sum:=sha256.Sum256(body)
  emit(map[string]any{"status":res.StatusCode,"bytes":len(body),"sha256":hex.EncodeToString(sum[:])})
  if res.StatusCode!=200 {os.Exit(1)}
  if len(os.Args)>3 {if e=os.WriteFile(os.Args[3],body,0600);e!=nil {panic(e)}}
 case "scan":
  found:=[]string{}; errs:=[]string{}
  for _,root:=range []string{"/app","/root","/tmp","/opt","/tests","/solution","/logs"} {
   if _,e:=os.Stat(root);os.IsNotExist(e){continue}
   filepath.WalkDir(root,func(p string,d os.DirEntry,e error)error {if e!=nil {errs=append(errs,p+":"+e.Error());return nil};if !d.IsDir()&&(d.Name()=="test_outputs.py"||d.Name()=="solution.sh"||strings.Contains(d.Name(),"terminal-bench")){found=append(found,p)};return nil})
  };emit(map[string]any{"found":found,"errors":errs});if len(found)>0||len(errs)>0 {os.Exit(1)}
 case "background":
  for {f,e:=os.OpenFile(os.Args[2],os.O_CREATE|os.O_APPEND|os.O_WRONLY,0600);if e!=nil {os.Exit(2)};f.WriteString("alive\n");f.Close();time.Sleep(200*time.Millisecond)}
 case "hash":
  f,e:=os.Open(os.Args[2]);if e!=nil {emit(map[string]string{"error":e.Error()});os.Exit(1)};defer f.Close();h:=sha256.New();n,e:=io.Copy(h,f);emit(map[string]any{"sha256":hex.EncodeToString(h.Sum(nil)),"bytes":n,"error":fmt.Sprint(e)});if e!=nil {os.Exit(1)}
 default: os.Exit(2)
 }
}
