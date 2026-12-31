package main

import "testing"

func TestInstrument(t *testing.T) {
	for src, want := range map[string]string{
		`switch(a){case"x":b()}`:      `switch( __switch(a)){case __case("x"):b()}`,
		`r?.[u].length||c`:            ` __len(r?.[ __key((u),r)])?.length||c`,
		`function f(){return"x"===y}`: `function f(){return __bin("x","===",y)}`,
		`a<b+1&&c`:                    ` __bin(a,"<", __bin(b,"+",1))&&c`,
		`t+=x.y`:                      `t=__bin(t,"+",x.y)`,
		`o[f()][k]=1`:                 `o[ __key((f()),o)][ __key((k))]=1`,
	} {
		if got := instrument("/src/m.js", src); got != want {
			t.Errorf("%s\n got %s\nwant %s", src, got, want)
		}
	}
}
