//go:build schedtest_ssa

package schedtest

type ChannelStep = channelStep

func BindChannelHistory[S comparable](m *Machine[S], step func(*S, Choice) ChannelStep) {
	m.bindChannelHistory(step)
}

func BindWaitGroupHistory[S comparable](m *Machine[S], wait func(*S, int) (string, int32)) {
	m.bindWaitGroupHistory(wait)
}
