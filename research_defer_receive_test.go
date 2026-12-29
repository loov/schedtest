package schedtest

import "testing"

func TestStudyDeferredReceive(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, name := range []string{"DeferredReceive", "DeferredReceivePanic"} {
		t.Run(name, func(t *testing.T) {
			fn := pkg.Func(name)
			for _, code := range [][]byte{fixedWithModel(t, fn), frameCode(t, fn, pkg.Func("receiveResult"))} {
				if name == "DeferredReceive" {
					checkStudyGraph(t, dir, fn, code, 15, 23, 9, 18, 0)
				} else {
					compareFixedStudy(t, dir, "deferreceive", code)
				}
			}
		})
	}
}
