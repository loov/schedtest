package compiler

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Run the original Go code for each generated program so the expected
// result depends on neither frame generation nor pruning.
func FuzzActorSchedules(f *testing.F) {
	f.Add(uint8(0), uint8(0))
	f.Add(uint8(3), uint8(2))
	f.Add(uint8(6), uint8(7))
	f.Fuzz(func(t *testing.T, operator, branch uint8) {
		op := []string{"+", "-", "^", "|", "&", "*"}[operator%6]
		condition := []string{"true", "old == 0", "w.Next == n", "old < w.Next"}[branch%4]
		size := 2
		load, store := "old:=w.Values[n]", "w.Values[n]"
		if branch&4 != 0 {
			size = 67
			load, store = "cell:=&w.Values[n];old:=*cell", "*cell"
		}
		extra := ""
		if operator&4 != 0 {
			extra = "old+=w.bias(n);old+=variant"
		}
		src := fmt.Sprintf(`package probe
 import "github.com/loov/schedtest"
 const variant=11
 type Buffer struct{Values [%d]int;Next int}
 //schedtest:atomic
 func(w *Buffer)bias(i int)int{if i==0{return 1};return w.Next}

 //schedtest:actor
 func Put(a *schedtest.Actor,w *Buffer){
 n:=a.Choose("choose",2)
 if n<0{return}
 %s
 if !a.Step("write"){return}
 %s
 if %s{%s=old %s (n+1)}
 w.Next=n
 }
 //schedtest:scenario Queue Put*2
 `, size, load, extra, condition, store, op)
		generated, err := compile("actors.go", []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		root, err := filepath.Abs("../..")
		if err != nil {
			t.Fatal(err)
		}
		mod := fmt.Sprintf("module probe\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", root)
		for name, content := range map[string]string{"go.mod": mod, "actors.go": src, DefaultOutput: string(generated), "probe_test.go": oracle} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("go", "test", "-mod=mod", "-count=1", ".")
		cmd.Dir = dir
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s\n%s", err, data, src)
		}
	})
}

const oracle = `package probe
import ("testing";"github.com/loov/schedtest"; "slices")
func TestSchedules(t *testing.T){
 type sample struct{Path string;World Buffer}
 var native,replayed []sample
 var w Buffer
 schedtest.Search(t,schedtest.Options{Trace:func(p []schedtest.Choice){
 native=append(native,sample{schedtest.Schedule(p),w})
 }},func(r *schedtest.Run){
 w=Buffer{}
 for range 2{r.Go(func(a *schedtest.Actor){Put(a,&w)})}
 })
 m:=newQueue()
 m.Check=func(s queueState)error{w=s.World;return nil}
 schedtest.Test(t,m,schedtest.WithOptions(schedtest.Options{Trace:func(p []schedtest.Choice){
 replayed=append(replayed,sample{schedtest.Schedule(p),w})
 }}),schedtest.Replay,schedtest.Exhaustive)
 if len(native)!=24||!slices.Equal(native,replayed){t.Fatal(native,replayed)}
 for _,item:=range native{
 if _,err:=m.Explore(schedtest.Options{Schedule:item.Path});err!=nil||w!=item.World{t.Fatal(err,item,w)}
 }
 schedtest.Test(t,newQueue(),schedtest.VerifyReductions())
 schedtest.Test(t,newQueue(),schedtest.Compact,schedtest.Audit)
}
`
