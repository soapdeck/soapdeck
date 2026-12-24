package jsonx

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

type sample struct {
	A     int       `json:"a"`
	U     uint8     `json:"u"`
	Big   int64     `json:"big"`
	Rate  float64   `json:"rate"`
	Text  string    `json:"text"`
	List  []int     `json:"list"`
	Inner []*sample `json:"inner"`
}

func TestDecimalsAreRounded(t *testing.T) {
	for in, want := range map[string]sample{
		`{"a":0.5}`:  {A: 1},
		`{"a":2.4 }`: {A: 2},
		`{"a":-1.6,"text":"-1.6 is 0.5","rate":0.5}`:                {A: -2, Text: "-1.6 is 0.5", Rate: 0.5},
		`{"list":[1.5,2,1.5],"inner":[{"a":1.5},{"a":7,"u":-3.2}]}`: {List: []int{2, 2, 2}, Inner: []*sample{{A: 2}, {A: 7}}},
		`{"a":1e30,"big":-1e30}`:                                    {A: 2147483647, Big: -2147483648},
		`{"a":1.0,"big":9007199254740993}`:                          {A: 1, Big: 9007199254740993},
		`{"rate":1.5,"a":3}`:                                        {A: 3, Rate: 1.5},
	} {
		var got sample
		if err := Unmarshal([]byte(in), &got); err != nil || !reflect.DeepEqual(got, want) {
			a, _ := json.Marshal(got)
			t.Errorf("%s: %s, %v", in, a, err)
		}
	}
	for _, in := range []string{`{"a":"0.5"}`, `{"a":true}`, `{"text":0.5}`, `{"a":0.5`, `{"a":0.5}}`, `{"a":{"x":0.5}}`} {
		if err := Unmarshal([]byte(in), &sample{}); err == nil {
			t.Errorf("%s was accepted", in)
		}
	}
}

func TestManyDecimalsDoNotHang(t *testing.T) {
	start := time.Now()
	_ = Unmarshal([]byte(`{"list":[`+strings.Repeat("0.5,", 50000)+`1]}`), &sample{})
	if d := time.Since(start); d > 30*time.Second {
		t.Errorf("took %v", d)
	} else {
		t.Log(d)
	}
}
