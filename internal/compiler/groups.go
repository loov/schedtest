package compiler

import "fmt"

// Each registration owns a contiguous range of actor IDs. Give that
// range its own frame type so one large local need not be reserved
// for every actor in the scenario.
func (e *emitter) frames() {
	if len(e.sites) > 0 {
		if len(e.groups) == 1 {
			e.line("Roots [%d]@rootsSSA", len(e.labels))
		} else {
			// Relocation can update registers in any group. Bind all
			// of them as one shared part before the private frames.
			e.line("Roots struct{")
			for _, b := range e.groups {
				e.line("G%d [%d]@roots%sSSA", b.first, b.end-b.first, b.suffix)
			}
			e.line("}")
		}
	}
	for _, b := range e.groups {
		if b.own != nil {
			e.line("Actors%s [%d]@laneSSA", b.suffix, b.end-b.first)
		} else {
			e.line("Actors%s [%d]@frame%sSSA", b.suffix, b.end-b.first, b.suffix)
		}
	}
	e.line("}")

	// Private backing IDs may be reused across groups. The nil ID
	// must be outside every group's range, even when only another
	// actor loads pointers from the shared heap.
	limit, nilID := 0, 0
	for _, b := range e.groups {
		l := b.layout
		limit = max(limit, l.limit())
		nilID = max(nilID, l.shared+len(l.private))
		e.callerType(b)
		e.line("type @frame%sSSA struct{PC int", b.suffix)
		if len(b.calls) > 0 {
			e.line("Caller @caller%sSSA", b.suffix)
		}
		if b.foreignRead {
			e.line("Foreign bool")
		}
		if b.varCount {
			e.line("Choices int")
		}
		for _, slot := range l.private {
			for _, g := range b.gates {
				if b.liveBacking(e, g, slot.id) != "" {
					e.line("%s [%d]%s", slot.name(), slot.size, slot.elem)
					break
				}
			}
		}
		for _, v := range b.saved {
			if !e.movable(l.refs[v]) {
				e.line("%s %s", b.names[v], l.frameType(v))
			}
		}
		e.line("}")
		if len(e.sites) > 0 {
			if b.stack != nil && len(b.stack.callerRoots) > 0 {
				e.line("type @callerRoots%sSSA struct{", b.suffix)
				for _, v := range b.stack.callerRoots {
					e.line("%s %s", b.names[v], l.frameType(v))
				}
				e.line("}")
			}
			e.line("type @roots%sSSA struct{", b.suffix)
			if b.stack != nil && b.stack.rootCount > 0 {
				e.line("Stack [%d]@stackRoots%sSSA", b.stack.capacity, b.suffix)
			}
			if b.stack != nil && len(b.stack.callerRoots) > 0 {
				e.line("Caller @callerRoots%sSSA", b.suffix)
			}
			for _, v := range b.saved {
				if e.movable(l.refs[v]) {
					e.line("%s %s", b.names[v], l.frameType(v))
				}
			}
			e.line("}")
		}
	}
	e.line("type @wordSSA = %s", word(limit))
	e.line("type @addrSSA struct{base,off @wordSSA}; type @sliceSSA struct{addr @addrSSA;n,limit @wordSSA}")
	if e.edges {
		e.edgeCode(nilID)
	}
}

// Use explicit field names for the frame and slice address. When a
// package contains several machines each gets its own type names,
// which would also change the names of embedded fields.
func (b *body) frame(index string) string {
	name := fmt.Sprintf("Actors%s[%s]", b.suffix, index)
	if b.own != nil {
		name += ".frame"
	}
	return name
}

func (b *body) actorFrame() string {
	return b.frame(fmt.Sprintf("id-%d", b.first))
}

func (e *emitter) roots(b *body) string {
	if len(e.groups) == 1 {
		return "s.Roots"
	}
	return fmt.Sprintf("s.Roots.G%d", b.first)
}

func (e *emitter) rootSlot(b *body) string {
	return fmt.Sprintf("%s[c.Actor-%d]", e.roots(b), b.first)
}

func (e *emitter) resumeName(b *body) string {
	if len(e.groups) > 1 {
		return Fragment("@run%dSSA", b.first)
	}
	return e.entryName()
}

// Clock updates and collection surround the entire dispatch, including
// the single-group case where the body itself is the entry point.
func (e *emitter) wrapsEntry() bool { return e.clock || len(e.sites) > 0 }

func (e *emitter) entryName() string {
	if e.wrapsEntry() {
		return pattern("@resumeSSA")
	}
	return pattern("@applySSA")
}

// Select by actor ID, never by label or function. Two registrations
// can use the same closure or have identical labels.
func (e *emitter) byGroup(id string, emit func(*body)) {
	if len(e.groups) == 1 {
		emit(e.groups[0])
		return
	}
	e.line("switch {")
	for _, b := range e.groups {
		e.line("case %s<%d:", id, b.end)
		emit(b)
	}
	e.line("}")
}

// A non-nil check copies the snapshot on every transition in the
// value search, even if the body would always return nil.
func (e *emitter) needsCheck() bool {
	for _, b := range e.checks {
		if !b.predicate {
			return true
		}
	}
	return e.timeAdd || e.panics || e.assertions || e.concat || e.metered
}

func (e *emitter) canBlock() bool {
	return e.timerSlots > 0 || e.hasChannels() || len(e.mutexes) > 0 || len(e.waitBudget) > 0
}

// Constant labels and their callbacks can be shared by all searches.
// Case-dependent labels live in the constructor, outside the snapshot.
func (e *emitter) actorLabels() {
	e.line("var @labelsSSA=[...]string{")
	for _, label := range e.labels {
		e.line("%q,", label)
	}
	e.line("}")
}

func (e *emitter) offers() {
	if e.dynamicLabels {
		e.line("@offerSSA:=func(s *@worldSSA,id int)(string,int){")
	} else {
		e.line("func @offerSSA(s *@worldSSA,id int)(string,int){")
	}
	e.byGroup("id", func(b *body) {
		e.line("switch s.%s.PC{case 0:return @labelsSSA[id],1", b.actorFrame())
		for _, g := range b.gates[1:] {
			if tm := b.timer[g.at]; tm != nil && b.timerChanges[g.at] == nil && !b.memory[g.at].static {
				e.line(`case %d:if due:=%s;due==0||due>s.Clock.Now{return "channel",0};return "channel",1`, g.pc, tm.slot("id"))
			} else if ctrl, ok := g.at.(*callControl); ok && ctrl.sleep != nil {
				e.line(`case %d:if s.Clock.Wake[id]>s.Clock.Now{return "sleep",0};return "wake",1`, g.pc)
			} else if op, ok := g.at.(*onceEnter); ok {
				e.line("case %d:if s.W%d!=1{return %q,1};return %q,0", g.pc, op.field, g.label, g.label)
			} else if op := b.cond[g.at]; op != nil {
				e.offerCond(b, g, op)
			} else if op := b.wait[g.at]; op != nil {
				e.line("case %d:if s.W%d!=0{return %q,0};return %q,1", g.pc, op.field, g.label, g.label)
			} else if op := b.mutex[g.at]; op != nil {
				e.offerMutex(b, g, op)
			} else if g.comm != nil {
				e.line("case %d:return @channelOfferSSA(s,id)", g.pc)
			} else if g.table != nil {
				e.line("case %d:return %q,int(%s.n)", g.pc, g.label, b.optionRegister(g))
			} else if g.choices != nil {
				e.line("case %d:return %q,s.%s.Choices", g.pc, g.label, b.actorFrame())
			} else {
				e.line("case %d:return %q,%d", g.pc, g.label, g.variants)
			}
		}
		e.line("}")
	})
	e.line("return \"\",0}")
	if e.dynamicLabels {
		e.line("m.Site=func(s @worldSSA,id int)string{")
	} else {
		e.line("func @siteSSA(s @worldSSA,id int)string{")
	}
	e.byGroup("id", func(b *body) {
		e.line("switch s.%s.PC{case 0:return @labelsSSA[id]+%q", b.actorFrame(), e.replaySite(b.fn, b.entryPos))
		for _, g := range b.gates[1:] {
			e.line("case %d:return @labelsSSA[id]+%q", g.pc, e.replaySite(b.fn, g.at.Pos()))
		}
		e.line("}")
	})
	e.line("return @labelsSSA[id]}")
}

func (e *emitter) dispatch(collection uint64) {
	if e.canBlock() {
		e.line("func @terminalSSA(s *@worldSSA)error{")
		for _, b := range e.groups {
			e.line("for i:=range s.Actors%s {if s.%s.PC>=0{return @st.Deadlock(i+%d)}}", b.suffix, b.frame("i"), b.first)
		}
		e.line("return nil}")
	}
	if !e.dynamicLabels {
		e.actorLabels()
		e.offers()
	}
	e.line("func @accessSSA(s *@worldSSA,id int)@st.Access{")
	// Enabling a peer can change its entire offer, even when the
	// buffer stays empty. Keep channel dependencies conservative.
	if !e.clock && !e.timeAdd && !e.panics && !e.assertions && !e.concat && !e.metered && !e.hasChannels() && (len(e.types) < 64 || len(e.types) == 64 && len(e.sites) == 0) {
		e.byGroup("id", func(b *body) {
			e.line("switch s.%s.PC{", b.actorFrame())
			for _, g := range b.gates {
				e.line("case %d:return @st.Access{Read:%d,Write:%d}", g.pc, g.read|collection, g.write|collection)
			}
			e.line("}")
		})
	}
	e.line("return @st.Access{Unknown:true}}")
	if len(e.groups) > 1 {
		e.line("func %s(s *@worldSSA,c @st.Choice,j *@st.Journal){", e.entryName())
		e.byGroup("c.Actor", func(b *body) { e.line("%s(s,c,j);return", e.resumeName(b)) })
		e.line("panic(\"invalid actor\")}")
	}
	if !e.needsCheck() {
		return
	}
	e.line("func @checkSSA(s *@worldSSA)error{")
	if e.metered {
		e.line(`if s.InstructionLimit!=""{return s.InstructionLimit}`)
	}
	if e.timeAdd {
		e.line("if s.TimeLimit{return %s}", timeLimit)
	}
	if e.concat {
		e.line("if s.TextLimit{return %s}", concatLimit)
	}
	if e.panics {
		e.line(`if s.Panic.Fault!=""{return s.Panic}`)
	}
	if e.assertions {
		e.line(`if s.Failure!=""{return s.Failure}`)
	}
	for _, b := range e.checks {
		if b.predicate {
			continue
		}
		e.line("if err:=@check%sSSA(s);err!=nil{return err}", b.suffix)
	}
	e.line("return nil}")
}
