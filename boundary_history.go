//go:build schedtest_ssa

package schedtest

type SSAChannelStep = ssaChannelStep

func BindSSAChannelHistory[S comparable](m *Machine[S], step func(*S, Choice) SSAChannelStep) {
	m.bindSSAChannelHistory(step)
}

func BindSSAWaitGroupHistory[S comparable](m *Machine[S], wait func(*S, int) (string, int32)) {
	m.bindSSAWaitGroupHistory(wait)
}

func BindSSAMemoryHistory[S comparable](m *Machine[S], access func(*S, int) (int64, string), syncs ...func(*S, *S, int, func(int, string))) {
	m.bindSSAMemoryHistory(access, syncs...)
}
