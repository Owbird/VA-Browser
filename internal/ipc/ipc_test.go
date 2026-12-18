package ipc

import (
	"context"
	"encoding/json"
	"testing"
)

func TestResponseJSON(t *testing.T) {
	r := Result("wait", nil, context.DeadlineExceeded)
	b, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	var decoded Response
	if e = json.Unmarshal(b, &decoded); e != nil || decoded.OK || decoded.Error.Code != "TIMEOUT" || !decoded.Error.Retryable {
		t.Fatalf("invalid timeout envelope: %s", b)
	}
}
