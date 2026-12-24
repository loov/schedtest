package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestSourceImportIdentity(t *testing.T) {
	const program = `package snapshotprogram
import (
IMPORTS
"net"
"github.com/loov/schedtest"
)
type alias = bufio.ReadWriter
type conn struct{}
func (conn) Hijack() (net.Conn, *alias, error) { return nil, nil, nil }
func implements[T any](c T) bool { _, ok := any(c).(http.Hijacker); return ok }
//LINE
func Setup(s *schedtest.Scenario) {
 s.Go("",func(*schedtest.Actor) {
  if !implements(conn{}) || implements(0) { panic("wrong method set") }
 })
}
`
	for _, imports := range []string{
		`"net/http"; "bufio"`,
		`"bufio"; "net/http"`,
		`"encoding/json"; "bytes"; "net/http"; "bufio"`,
	} {
		t.Run(imports, func(t *testing.T) {
			src := strings.Replace(program, "IMPORTS", imports, 1)
			if strings.Contains(imports, "json") {
				src += `func compact(b *bytes.Buffer) { json.Compact(b,nil) }`
			}
			m := compileDirectives(t, false, src)
			if _, err := m.Explore(schedtest.Options{}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
