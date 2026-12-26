package schedtest

// This adapter is specific to the PageHits measurement. The value
// machine keeps the same check, offer and state layout as the direct
// emitter. Only the actor runs through register dispatch. Include the
// conversion between a live scalar and the model frame in its cost.
const studyPageStorage = `package schedtest
import "golang.org/x/tools/go/ssa"

func StudyDispatch(m Machine[ModelState]) func(int,int,int,int,int)(int,int,int,int) {
 s:=m.model.view(m.Initial).fork(-1)
 if len(s.actors)!=4 || len(s.checks)!=1 {panic("unexpected PageHits shape")}
 s.checks=nil // the typed machine checks every successor
 flat:=make([]int64,s.size)
 for i:=range flat {flat[i]=s.load(int64(i))}
 s.flat=flat
 var w workspace
 var parked [4][3]thread
 var hit,served int64
 var slot int
 for actor:=range parked {
  t:=&s.actors[actor]
  *t=t.clone()
  f:=t.top()
  if len(f.fn.FreeVars)!=2 || len(f.fn.Params)!=1{panic("unexpected captures")}
  hit,served=f.regs[0],f.regs[1]
  slot=f.slots[f.code[0].(*ssa.UnOp)]
  for pc:=range 3{
   parked[actor][pc]=t.clone()
   if pc!=2{s.advanceWith(Choice{Actor:actor},&w)}
  }
 }
 var frames [1]frame
 regs:=make([]int64,len(parked[0][0].top().regs))
 return func(actor,pc,seen,hits,total int)(int,int,int,int){
  t:=&s.actors[actor]
  *t=parked[actor][pc]
  frames[0]=t.frames[0]
  t.frames=frames[:]
  f:=t.top()
  copy(regs,f.regs)
  f.regs=regs
  if pc!=0{regs[slot]=int64(seen)}
  flat[hit],flat[served]=int64(hits),int64(total)
  s.advanceWith(Choice{Actor:actor},&w)
  if s.failure!=""{panic(s.failure)}
  next,saved:=-1,0
  if len(t.frames)>0{
   next,saved=pc+1,int(t.top().regs[slot])
   if next>=3 || t.top().pc!=parked[actor][next].top().pc {panic("unexpected continuation")}
  }
  return next,saved,int(flat[hit]),int(flat[served])
 }
}
`

const studyPageAdapter = `
func dispatchSSA() st.Machine[worldSSA] {
 model,err:=st.Compile(PageHits)
 if err!=nil{panic(err)}
 if model.CompiledBlocks==0{panic("no compiled blocks")}
 run:=st.StudyDispatch(model)
 m:=machineSSA()
 m.Resume=func(s worldSSA,c st.Choice)worldSSA{
  f:=&s.Actors[c.Actor]
  f.PC,f.r0,s.W0,s.W1=run(c.Actor,f.PC,f.r0,s.W0,s.W1)
  return s
 }
 return m
}
func checkDispatch(t *testing.T) {
 want,got:=machineSSA(),dispatchSSA()
 visited:=map[worldSSA]bool{}
 var walk func(worldSSA)
 walk=func(s worldSSA) {
  if visited[s]{return}
  visited[s]=true
  for i:=range 4{
   label,n:=want.Offer(s,i)
   if n==0{continue}
   c:=st.Choice{Actor:i,Label:label}
   x,y:=want.Resume(s,c),got.Resume(s,c)
   if x!=y{t.Fatal(s,c,x,y)}
   walk(x)
  }
 }
 walk(want.Initial)
 // The search counts successors. This walk includes the initial world.
 if len(visited)!=1121{t.Fatal(len(visited))}
}
`
