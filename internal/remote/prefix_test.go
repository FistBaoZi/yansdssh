package remote

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestPrefixDigestReply(t *testing.T) {
	sum := sha256.Sum256([]byte("fixture"))
	raw := fmt.Sprintf("%x  -\n", sum)
	if got, ok := parsePrefix(raw); !ok || sum != got {
		t.Fatal("拒绝有效的核验结果")
	}
	for _, v := range []string{"", raw + "unexpected", strings.Repeat("z", 64) + "  -", strings.Repeat("0", 65) + "  -", raw + raw} {
		if _, ok := parsePrefix(v); ok {
			t.Errorf("接受了错误的核验结果 %q", v)
		}
	}
}
