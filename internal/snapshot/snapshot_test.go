package snapshot

import (
	"github.com/chromedp/cdproto/accessibility"
	"testing"
)

func TestBuild(t *testing.T) {
	nodes := []*accessibility.Node{{Role: &accessibility.Value{Value: []byte(`"button"`)}, Name: &accessibility.Value{Value: []byte(`"Save"`)}, BackendDOMNodeID: 42}}
	var next uint64
	es, refs, truncated := Build(nodes, 0, 10, &next)
	if truncated || len(es) != 1 || refs[es[0].Ref].Backend != 42 {
		t.Fatalf("unexpected snapshot: %v %v", es, refs)
	}
}
