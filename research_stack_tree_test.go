package schedtest

import "testing"

func TestStudyStackTree(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := studyPackage(t, dir)
	for _, tc := range []struct {
		name, helper, fixture    string
		states, steps, runs, all int
	}{
		{"Trees", "twiceRec", "stacktree", 5, 5, 1, 1},
		{"DeepTree", "twiceRec", "deeptree", 66, 66, 1, 1},
		{"StackTreeChoice", "foldTree", "stacktreechoice", 47, 68, 25, 27},
		{"StackTreeRoots", "treeEnds", "treeroots", 84, 144, 62, 924},
		{"StackTreePrivate", "consumeTree", "treeprivate", 3, 3, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.all)
			code := frameCode(t, fn, pkg.Func(tc.helper))
			checkStudyGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			checkFixedStudy(t, dir, tc.fixture, code)
		})
	}
}
