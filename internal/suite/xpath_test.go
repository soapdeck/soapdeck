package suite

import (
	"strings"
	"testing"
)

const xpathDoc = `<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><o:Order xmlns:o="urn:o" id="A-1" o:kind="x">
  <o:item id="4"><o:name>four</o:name><o:price>4.50</o:price></o:item>
  <o:item id="5" type="x" o:type="y"><o:name>five</o:name><o:price>10</o:price></o:item>
  <o:status> ready </o:status><o:status2>ready</o:status2><o:empty/>
  <o:owner>O'Neill and Sons</o:owner><o:url>http://x.example/a?b=c&amp;d!=e</o:url><o:path>/usr/local</o:path><o:flag>true</o:flag>
</o:Order></s:Body></s:Envelope>`

func TestXPathChecks(t *testing.T) {
	for _, c := range []struct {
		check string
		pass  bool
	}{
		// a path, or a path compared with text: quotes are optional, and the text may hold anything
		{`//name`, true}, {`name`, true}, {`//o:name`, true}, {`//wrong:name`, true}, {`//nosuch`, false}, {`//empty`, true}, {`/Envelope/Body/Order/@id`, true},
		{`//name = four`, true}, {`//name = 'four'`, true}, {`//name = "four"`, true}, {`//name=four`, true}, {`name = four`, true}, {`//name = five`, false},
		{`//o:item[2]/o:name = five`, true}, {`//Order/@id = A-1`, true}, {`//status = ready`, true}, {`//status/text() = ready`, true}, {`//empty = ''`, true}, {`//empty =`, true},
		{`//owner = O'Neill and Sons`, true}, {`//owner = O'Neill and Daughters`, false}, {`//url = http://x.example/a?b=c&d!=e`, true}, {`//path = /usr/local`, true},
		{`//name != five`, true}, {`//name != four`, false}, {`//owner != Neill or Sons`, true}, {`//path != /usr/share`, true}, {`//url != http://x.example/`, true},
		{`//price = 4.5`, false}, {`//price = 4.50`, true}, // text, not numbers
		{`//nosuch = x`, false}, {`//nosuch = ''`, false},

		// nothing found is not "different"
		{`//nosuch != ERROR`, false}, {`//Order/@nosuch != x`, false}, {`//item[@id='6']/name != five`, false},

		// a condition inside brackets
		{`//item[@id='5']`, true}, {`//item[@id='6']`, false}, {`//item[@id='5']/name = five`, true}, {`//item[@id='4']/name = five`, false}, {`//item[@id='5']/name != five`, false},
		{`//item[@id='5']/name != four`, true}, {`//item[@id = '5']/name = five`, true}, {`//item[@id=5]/name = five`, true}, {`//item[o:name='five']/o:price = 10`, true}, {`//item[name!='four']/name = five`, true},
		{`//item[@id='5' and @type='x']/name = five`, true}, {`//item[@id='5' and @type='z']/name = five`, false}, {`//item[o:price > 5]/o:name = five`, true}, {`//item[last()]/name = 'five'`, true},
		{`item[last()]/name = five`, true}, {`(//item)[2]/name = five`, true}, {`//item[contains(name, 'iv')]/@id = 5`, true}, {`//*[local-name()='item' and namespace-uri()='urn:o'][2]/@id = 5`, true},
		{`//*[local-name()='item' and namespace-uri()='urn:other']`, false}, {`//*[name()='o:status2'] = ready`, true}, {`//*:name = four`, true}, {`//Order/@o:kind = x`, true}, {`//o:item[2]/@o:type`, true},

		// functions
		{`count(//item) = 2`, true}, {`count(//o:item) = 2`, true}, {`count(//item)=2`, true}, {`count(//item) = 2.0`, true}, {`count(//item) = 3`, false}, {`count(//item) != 3`, true}, {`count(//item) != 2`, false}, {`count(//nosuch) = 0`, true},
		{`not(//nosuch)`, true}, {`not(//name)`, false}, {`exists(//name)`, true}, {`exists(//name) = true`, true}, {`exists(//nosuch) = false`, true}, {`exists(//nosuch)`, false}, {`boolean(//name) = true()`, true},
		{`starts-with(//status2, 're')`, true}, {`starts-with(//status2, 'x')`, false}, {`contains(//owner, 'Neill') = true`, true}, {`string-length(//status2) = 5`, true}, {`sum(//price) = 14.5`, true}, {`normalize-space(//status) = ready`, true},
		{`//status2 = concat('rea', 'dy')`, true}, {`//status2 = ('open', 'ready')`, true}, {`//status2 = ('open', 'closed')`, false}, {`//status2 != concat('rea', 'dy')`, false}, {`xs:decimal(//item[1]/price) = 4.5`, true}, {`number((//price)[1]) = 4.5`, true}, {`starts-with((//name)[1], 'fo')`, true},

		// comparisons and longer conditions
		{`//price > 5`, true}, {`//price > 10`, false}, {`//price >= 10`, true}, {`//price < 4`, false}, {`//item[1]/price <= 4.5`, true}, {`count(//item) > 1`, true}, {`//nosuch > 5`, false},
		{`//status2 = 'ready' and //item[2]/name = 'five'`, true}, {`//status2 = 'ready' and //name = 'six'`, false}, {`//status2 = 'x' or //name = 'four'`, true}, {`//status2 != 'x' and //name = 'six'`, false}, {`//name and //status2 = 'ready'`, true},
		{`//name and //flag = true`, false}, {`not(//nosuch) and count(//item) = 2`, true}, {`//item[1]/name = //item[2]/name`, false}, {`//status2 = //status2`, true}, {`//item[1]/@id != //item[2]/@id`, true}, {`//status2 != //status2`, false},
		{`//status2 != //nosuch`, false}, {`every $i in //item satisfies $i/price = 10`, false}, {`some $i in //item satisfies $i/o:price = 10`, true}, {`every $i in //item satisfies $i/price > 1`, true}, {`if (//name) then //flag = 'true' else false()`, true},
		{`//* and //flag = true`, false}, {`(//price)[1] * 2 = 9`, true}, {`//item/@* and //flag = 'true'`, true}, {`//status2 = 'open' or 'ready'`, false}, {`//Order/item[1]/following-sibling::o:item/name = five`, true},
		{`//item[namespace-uri()='urn:o' and @id='5']/name = five`, true}, {`//o:item[namespace-uri()='urn:o' and o:name='five']/@id = 5`, true}, {`//o:*[name()='o:status2' and 1=1] = ready`, true},
		{`//path != //status2`, true}, {`//path != /`, true}, {`//owner != Failed (timeout)`, true}, {`//url != a@b.example`, true}, {`//flag = (true)`, false},
		{`declare namespace a='urn:o;x'; declare default element namespace "urn:o"; //a:item[2]/a:name = five`, true},

		// mistakes fail, with a message
		{``, false}, {`= 5`, false}, {`count(//item`, false}, {`//item[@id='5'`, false}, {`nosuchfunction(//item) = 1`, false}, {`//name >`, false},
	} {
		t.Run(c.check, func(t *testing.T) {
			t.Parallel()
			if pass, msg := evalXPath(xpathDoc, c.check); pass != c.pass || msg == "" {
				t.Errorf("pass %v, want %v: %s", pass, c.pass, msg)
			}
		})
	}
	if pass, msg := evalXPath("<html><br>503</html>", "not(//error)"); pass {
		t.Errorf("a response that is not XML: %s", msg)
	}
	for check, want := range map[string]string{
		`//name = five`:                    `value is "four"`,
		`count(//item) = 3`:                `the condition is false: count(//item) is "2"`,
		`//price > 10`:                     `the condition is false: //price is "4.50"`,
		`//nosuch > 10`:                    `the condition is false: no node matches //nosuch`,
		`//flag = 'true' and //name = 'x'`: `the condition is false: //flag is "true"`,
		`starts-with(//name, 'f')`:         `XPath error XPTY0004: `,
		`count(//item`:                     `XPath error XPST0003: `,
	} {
		if _, msg := evalXPath(xpathDoc, check); !strings.HasPrefix(msg, want) || strings.ContainsAny(msg, "\n") {
			t.Errorf("%s: message %q, want %q", check, msg, want)
		}
	}
}

func TestExtractWithXPath(t *testing.T) {
	for _, c := range []struct {
		expr, want string
		found      bool
	}{
		{`//name`, "four", true}, {`//status`, "ready", true}, {`//item[-1]/name`, "five", true}, {`//item[@id="5"]/name`, "five", true}, {`//name[text()='five']/../price`, "10", true}, {`//empty`, "", true}, {`//nosuch`, "", false},
		{`//*[local-name()='status2']`, "ready", true}, {`//*[name()='o:status2']`, "ready", true}, {`/s:Envelope//o:Order/@id`, "A-1", true},
		{`//*:name`, "four", true}, {`//Order/@o:kind`, "x", true}, {`//item[@id = '5']/name`, "five", true}, {`(//item)[2]/@id`, "5", true}, {`count(//item)`, "2", true}, {`//item[last()]/name`, "five", true}, {`//item[price > 5]/name`, "five", true},
		{`//@type`, "x", true}, {`//item[3]/name | //status2`, "ready", true}, {`string-join(//name, ',')`, "four,five", true}, {`//item[position() = 3]`, "", false},
	} {
		if got, found, err := SelectText(xpathDoc, c.expr); got != c.want || found != c.found || err != nil {
			t.Errorf("%-40s %q %v, want %q %v: %v", c.expr, got, found, c.want, c.found, err)
		}
	}
	for _, bad := range []string{"", "//item[", "count(//item", "nosuchfunction()"} {
		if got, _, err := SelectText(xpathDoc, bad); err == nil {
			t.Errorf("%q: no error, got %q", bad, got)
		}
	}
}
