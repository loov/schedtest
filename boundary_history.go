//go:build schedtest_ssa

package schedtest

type SSAChannelStep = ssaChannelStep

func BindSSAChannelHistory[S comparable](m *Machine[S], step func(*S, Choice) SSAChannelStep) {
	m.bindSSAChannelHistory(step)
}
