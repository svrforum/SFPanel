package logs

import (
	"encoding/json"
	"testing"
)

// Korean names lost every letter to the id: one was refused as empty, and any
// two others "already existed".
func TestCustomSourceID(t *testing.T) {
	seen := map[string]string{}
	for _, name := range []string{"엔진엑스", "웹 접속", "메일 서버", "nginx 접속", "nginx 오류"} {
		id := customSourceID(name)
		if other, taken := seen[id]; taken {
			t.Errorf("%q and %q share the id %q", name, other, id)
		}
		seen[id] = name
	}
	if got := customSourceID("My App_log"); got != "custom-my-app_log" {
		t.Errorf("an ASCII name became %q: ids already stored would change", got)
	}
}

func TestValidTextMatchesWhatAReadAnswers(t *testing.T) {
	line := []byte("err \xc7\xd1 end")
	raw, _ := json.Marshal(string(line))
	var read string
	if err := json.Unmarshal(raw, &read); err != nil {
		t.Fatal(err)
	}
	if got := string(validText(line)); got != read {
		t.Errorf("live %q, read %q", got, read)
	}
}
