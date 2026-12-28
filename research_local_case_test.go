package schedtest

import "testing"

func TestStudyLocalCase(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestModelLocal$", ".")
	guardBoundary(t, map[string]string{})
	studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestLocal(Rejections)?$", ".")
}
