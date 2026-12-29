//go:build schedtest_ssa

package schedtest

type ChannelStep = channelStep

func BindChannelHistory[S comparable](m *Machine[S], step func(*S, Choice) ChannelStep) {
	m.bindChannelHistory(step)
}

func BindWaitGroupHistory[S comparable](m *Machine[S], wait func(*S, int) (string, int32)) {
	m.bindWaitGroupHistory(wait)
}

func BindMemoryHistory[S comparable](m *Machine[S], access func(*S, int) (int64, string), syncs ...func(*S, *S, int, func(int, string))) {
	m.bindMemoryHistory(access, syncs...)
}
