package schedtest

import (
	"testing"
)

func TestFixedInitialChannel(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"TestSelectVariants", "TestSelectVariants", "", pairedProbe("InitialChannel", false)},
		{"TestNativeImplicitChoice", "TestNativeImplicitChoice", "", pairedProbe("InitialChannel", true)},
	})
}

func TestFixedChannelGraphs(t *testing.T) {
	runModelProbes(t, []modelProbe{
		modelGraph("TestSelectCannotPark", 8, 12, 5, 6),
		modelGraph("TestChannels", 14, 20, 7, 12),
		{"TestBufferedHandoff", "TestBufferedHandoff", "full", graph(19, 30, 12, 25)},
	})
}

func TestFixedCaseChannelHistory(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"History", "TestChannelWaitHistory", "", fixedProbe("ChannelHistory")},
	})
}
