package legado

import "testing"

const demoHTML = `<html><body>
<div id="list">
  <div class="item"><h3><a href="/book/1">诡秘之主</a></h3><span class="author">爱潜水的乌贼</span><em>123万字</em></div>
  <div class="item"><h3><a href="/book/2">宿命之环</a></h3><span class="author">爱潜水的乌贼</span><em>45.6万字</em></div>
</div>
<a class="next" href="/page/2">下一页</a>
</body></html>`

func newDemoDoc() *Doc {
	d := NewDoc([]byte(demoHTML))
	d.Base = "https://demo.test/search?q=abc"
	return d
}

func TestEvalCSS(t *testing.T) {
	d := newDemoDoc()
	if got := d.Eval(`@css:#list .item@text`); len(got) != 2 {
		t.Fatalf("匹配 2 个条目，得到 %d 个: %v", len(got), got)
	}
	if got := firstOf(d.Eval(`@css:.item!0 h3 a@text`)); got != "诡秘之主" {
		t.Fatalf("下标 + 后代选择器失败: %q", got)
	}
	if got := firstOf(d.Eval(`@css:.item!-1 h3 a@text`)); got != "宿命之环" {
		t.Fatalf("负下标失败: %q", got)
	}
}

func TestEvalXPath(t *testing.T) {
	d := newDemoDoc()
	got := d.Eval(`@xpath://div[@id="list"]/div/h3/a/text()`)
	if len(got) != 2 || got[0] != "诡秘之主" {
		t.Fatalf("xpath 文本节点失败: %v", got)
	}
	if got := firstOf(d.Eval(`@xpath://a[@class="next"]/@href`)); got != "https://demo.test/page/2" {
		t.Fatalf("xpath 属性 + 相对地址补全失败: %q", got)
	}
}

func TestEvalJSON(t *testing.T) {
	raw := `{"data":{"list":[
		{"name":"诡秘之主","author":"乌贼","url":"/b/1"},
		{"name":"宿命之环","author":"乌贼","url":"/b/2"}
	]}}`
	d := NewDoc([]byte(raw))
	d.Base = "https://demo.test/api"
	if !d.IsJSON() {
		t.Fatal("应识别为 JSON")
	}
	names := d.Eval(`@json:$.data.list[*].name`)
	if len(names) != 2 || names[0] != "诡秘之主" {
		t.Fatalf("jsonpath 星号失败: %v", names)
	}
	if got := firstOf(d.Eval(`@json:$.data.list[1].name`)); got != "宿命之环" {
		t.Fatalf("jsonpath 下标失败: %q", got)
	}
}

func TestEvalFallbackAndConcat(t *testing.T) {
	d := newDemoDoc()
	got := firstOf(d.Eval(`@css:.missing@text || @css:.item!0 h3 a@text`))
	if got != "诡秘之主" {
		t.Fatalf("|| 回退失败: %q", got)
	}
	got = firstOf(d.Eval(`@css:.item!0 .author@text && @css:.item!0 h3 a@text`))
	if got != "爱潜水的乌贼诡秘之主" {
		t.Fatalf("&& 拼接失败: %q", got)
	}
}

func TestEvalRegex(t *testing.T) {
	d := newDemoDoc()
	if got := firstOf(d.Eval(`@css:.item!0 em@text##(\d+\.?\d*)`)); got != "123" {
		t.Fatalf("## 只给正则应取第一个分组: %q", got)
	}
	// 剥掉单位：第三段留空即全文替换
	if got := firstOf(d.Eval(`@css:.item!0 em@text##万字##`)); got != "123" {
		t.Fatalf("## 空替换失败: %q", got)
	}
	if got := firstOf(d.Eval(`@css:.item!0 em@text##万##¥##true`)); got != "123¥字" {
		t.Fatalf("## replaceFirst 失败: %q", got)
	}
	if got := firstOf(d.Eval(`@css:.item!0 em@text##123##`)); got != "万字" {
		t.Fatalf("## 指定子串删除失败: %q", got)
	}
}

func TestSplitTopSkipsVars(t *testing.T) {
	// || 出现在 {{}} 里不能当回退分隔符切
	parts := splitTop(`a{{x||y}}b||c`, "||")
	if len(parts) != 2 || parts[0] != "a{{x||y}}b" || parts[1] != "c" {
		t.Fatalf("占位符内的 || 被误切: %#v", parts)
	}
}
