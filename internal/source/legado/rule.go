// 规则求值器：把 Legado 的规则表达式落到真实 HTML / JSON 上。
//
// 规则语法（L1 支持的部分）：
//
//	@css:.book-item!0@text      选择器 + 取值后缀
//	@xpath://div[@id="list"]/a
//	@json:$.data.books[*].name
//	a@href || b@href            多个候选取第一个有值的
//	a@text && b@text            结果按序拼接
//	x@text##作者：##            ## 之后是正则清洗
//	@css:li!1                   下标，!-1 表示倒数第一个
//
// 不支持 @js: / <js> / {{表达式}}——这类规则在静态评级阶段就被标成 needs_js，
// 由 L2（内嵌 JS 引擎）处理，这里遇到直接返回空值。
package legado

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/andybalholm/cascadia"
	"github.com/antchfx/htmlquery"
	"github.com/antchfx/xpath"
	"golang.org/x/net/html"
)

// Doc 是一次抓取结果的解析上下文，HTML 与 JSON 两套视图按需构建。
type Doc struct {
	Raw    []byte
	Base   string // 站点基准地址，用来把相对链接补全
	root   *html.Node
	json   any
	isJSON bool
	parsed bool
}

// NewDoc 嗅探内容形态：以 { 或 [ 开头的当 JSON，其余当 HTML。
func NewDoc(raw []byte) *Doc {
	d := &Doc{Raw: raw}
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}))
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		d.isJSON = true
	}

	// Legado 的默认取值是 HTML，但不少站点返回 JSON 接口；两边都尝试一次代价不高。
	d.root, _ = html.Parse(bytes.NewReader(raw))
	return d
}

// IsJSON 报告内容是否按 JSON 解析。
func (d *Doc) IsJSON() bool { return d.isJSON }

// Eval 在整篇文档上求值，返回全部匹配结果。
func (d *Doc) Eval(rule string) []string {
	if strings.TrimSpace(rule) == "" {
		return nil
	}
	start := []node{{doc: d}}
	return d.evalOn(start, rule)
}

// EvalOn 在给定节点集合上求值，用于 bookList 之后的子规则。
func (d *Doc) EvalOn(nodes []node, rule string) []string {
	if strings.TrimSpace(rule) == "" {
		return nil
	}
	return d.evalOn(nodes, rule)
}

// SelectNodes 只做选择、不做取值，用来拿 bookList / chapterList。
func (d *Doc) SelectNodes(rule string) []node {
	return d.evalNodes([]node{{doc: d}}, rule)
}

// evalNodes 按 || 回退逐个尝试，返回第一个有命中的选择器结果（不带取值）。
func (d *Doc) evalNodes(cur []node, raw string) []node {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	e := parseExpr(raw)
	for _, alt := range e.alts {
		nodes, _ := d.evalSelector(cur, strings.TrimSpace(alt))
		if len(nodes) > 0 {
			return nodes
		}
	}
	return nil
}

// node 是 HTML 节点与 JSON 值的统一表示。
type node struct {
	doc *Doc
	h   *html.Node
	j   any
	js  bool
}

func (n node) str() string {
	switch v := n.j.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		return compactJSON(v)
	}
}

func (d *Doc) jsonRoot() any {
	if d.parsed {
		return d.json
	}
	d.parsed = true
	var v any
	if err := json.Unmarshal(d.Raw, &v); err == nil {
		d.json = v
	}
	return d.json
}

// ---------- 表达式结构 ----------

// expr 是一条完整的规则：候选项（||）+ 正则清洗（##）。
type expr struct {
	alts []string
	re   *regexRule
}

type regexRule struct {
	pattern      string
	repl         string
	hasRepl      bool
	replaceFirst bool // 第三段为 true/1 时只替换第一个匹配
}

func parseExpr(raw string) expr {
	e := expr{}
	base := raw
	if i := strings.Index(raw, "##"); i >= 0 {
		base = raw[:i]
		e.re = parseRegex(raw[i+2:])
	}
	e.alts = splitTop(base, "||")
	return e
}

// parseRegex 解析 ## 之后的部分：pattern[##replacement[##replaceFirst]]
// 第三段是布尔值（Legado 用 toBoolean 解析），不是分组序号。
func parseRegex(s string) *regexRule {
	r := &regexRule{}
	parts := strings.SplitN(s, "##", 3)
	r.pattern = strings.TrimSpace(parts[0])
	if len(parts) >= 2 {
		r.repl = parts[1]
		r.hasRepl = true
	}
	if len(parts) >= 3 {
		switch strings.ToLower(strings.TrimSpace(parts[2])) {
		case "true", "1":
			r.replaceFirst = true
		}
	}
	if r.pattern == "" {
		return nil
	}
	return r
}

func (r *regexRule) apply(s string) string {
	re, err := regexp.Compile(r.pattern)
	if err != nil {
		return s
	}
	if !r.hasRepl {
		// 只写正则：取第一个匹配的第 1 个分组，没有分组就当没匹配上
		m := re.FindStringSubmatch(s)
		if len(m) > 1 {
			return m[1]
		}
		return ""
	}
	if r.replaceFirst {
		return replaceFirstString(re, s, r.repl)
	}
	return re.ReplaceAllString(s, r.repl)
}

// splitTop 按分隔符切分，跳过 {{ }} 表达式内部。
func splitTop(s, sep string) []string {
	var out []string
	depth := 0
	start := 0
	for i := 0; i+len(sep) <= len(s); i++ {
		if strings.HasPrefix(s[i:], "{{") {
			depth++
			i++
			continue
		}
		if strings.HasPrefix(s[i:], "}}") && depth > 0 {
			depth--
			i++
			continue
		}
		if depth == 0 && strings.HasPrefix(s[i:], sep) {
			out = append(out, s[start:i])
			i += len(sep) - 1
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}

// ---------- 求值 ----------

func (d *Doc) evalOn(cur []node, raw string) []string {
	e := parseExpr(raw)
	for _, alt := range e.alts {
		vals := d.evalAlt(cur, alt)
		vals = trimEmpty(vals)
		if len(vals) > 0 {
			if e.re != nil {
				vals = applyRegex(vals, e.re)
				vals = trimEmpty(vals)
			}
			if len(vals) > 0 {
				return vals
			}
		}
	}
	return nil
}

// evalAlt 处理单个候选，支持用 && 拼接多段。
func (d *Doc) evalAlt(cur []node, alt string) []string {
	segs := splitTop(alt, "&&")
	if len(segs) == 1 {
		return d.evalSeg(cur, strings.TrimSpace(alt))
	}

	// && 拼接：各段结果按位拼接；长度不一致时追加到第一段后面
	var base []string
	for i, seg := range segs {
		vals := d.evalSeg(cur, strings.TrimSpace(seg))
		if i == 0 {
			base = vals
			continue
		}
		if len(base) == 0 {
			base = vals
			continue
		}
		for j := range base {
			if j < len(vals) {
				base[j] += vals[j]
			}
		}
	}
	return base
}

// evalSeg 求一段：选择器链 + 取值后缀。
func (d *Doc) evalSeg(cur []node, seg string) []string {
	if seg == "" {
		return nil
	}
	// 纯取值后缀（例如直接把上一步节点的 text 取出）
	if getter, ok := asGetter(seg); ok {
		return collectValues(cur, getter)
	}

	nodes, getter := d.evalSelector(cur, seg)
	if len(nodes) == 0 {
		return nil
	}
	if getter == nil {
		g := valueGetter{kind: "text"}
		getter = &g
	}
	return collectValues(nodes, *getter)
}

// valueGetter 描述取值方式。
type valueGetter struct {
	kind string // text / textNodes / ownText / html / href / src / attr / all
	attr string
}

var getterNames = map[string]bool{
	"text": true, "textNodes": true, "ownText": true, "html": true,
	"href": true, "src": true, "all": true, "content": true,
}

func asGetter(seg string) (valueGetter, bool) {
	if !strings.HasPrefix(seg, "@") {
		return valueGetter{}, false
	}
	body := seg[1:]
	if strings.HasPrefix(body, "attr:") {
		return valueGetter{kind: "attr", attr: strings.TrimSpace(body[5:])}, true
	}
	if strings.HasPrefix(body, "attr-") {
		return valueGetter{kind: "attr", attr: strings.TrimSpace(body[5:])}, true
	}
	switch body {
	case "content":
		return valueGetter{kind: "all"}, true
	}
	if body == "all" {
		return valueGetter{kind: "all"}, true
	}
	if getterNames[body] {
		return valueGetter{kind: body}, true
	}
	return valueGetter{}, false
}

// evalSelector 拆出前缀与取值后缀，返回匹配到的节点。
func (d *Doc) evalSelector(cur []node, seg string) ([]node, *valueGetter) {
	kind := "css"
	rest := seg

	switch {
	case strings.HasPrefix(seg, "@css:"):
		kind, rest = "css", seg[len("@css:"):]
	case strings.HasPrefix(seg, "@CSS:"):
		kind, rest = "css", seg[len("@CSS:"):]
	case strings.HasPrefix(seg, "@xpath:"):
		kind, rest = "xpath", seg[len("@xpath:"):]
	case strings.HasPrefix(seg, "@XPath:"):
		kind, rest = "xpath", seg[len("@XPath:"):]
	case strings.HasPrefix(seg, "@json:"):
		kind, rest = "json", seg[len("@json:"):]
	case strings.HasPrefix(seg, "$"):
		kind = "json"
	}

	// 取值后缀可以出现多次（@html@text 这种链式取值按最后一个算）
	var getter *valueGetter
	if idx := lastGetterIndex(rest, kind); idx >= 0 {
		if g, ok := asGetter(rest[idx:]); ok {
			getter = &g
			rest = rest[:idx]
		}
	}

	// 下标 !n 可以出现在选择器中间：`.item!0 h3 a` 表示「第 0 个 item 的标题」
	selA, index, selB := splitIndex(rest)

	selA = strings.TrimSpace(selA)
	selB = strings.TrimSpace(selB)

	out := cur
	if selA != "" {
		out = d.applySelector(kind, cur, selA)
	}
	if index != -999 && len(out) > 0 {
		i := index
		if i < 0 {
			i = len(out) + i
		}
		if i >= 0 && i < len(out) {
			out = []node{out[i]}
		} else {
			out = nil
		}
	}
	if selB != "" && len(out) > 0 {
		out = d.applySelector(kind, out, selB)
	}
	return out, getter
}

// splitIndex 拆出选择器里的 !n 下标，返回 前段、下标、后段。
// 没找到合法下标时中间值返回 -999。
func splitIndex(sel string) (string, int, string) {
	for i := 0; i < len(sel); i++ {
		if sel[i] != '!' {
			continue
		}
		j := i + 1
		if j < len(sel) && sel[j] == '-' {
			j++
		}
		start := j
		for j < len(sel) && sel[j] >= '0' && sel[j] <= '9' {
			j++
		}
		if j == start {
			continue
		}
		n, err := strconv.Atoi(sel[i+1 : j])
		if err != nil {
			continue
		}
		return sel[:i], n, sel[j:]
	}
	return sel, -999, ""
}

func (d *Doc) applySelector(kind string, cur []node, sel string) []node {
	var out []node
	for _, n := range cur {
		switch kind {
		case "json":
			out = append(out, d.selectJSON(n, sel)...)
		case "xpath":
			out = append(out, d.selectXPath(n, sel)...)
		default:
			out = append(out, d.selectCSS(n, sel)...)
		}
	}
	return out
}

func lastGetterIndex(s string, kind string) int {
	// 从右往左找第一个能当作取值后缀的 @
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] != '@' {
			continue
		}
		// xpath 里的 /@href 是属性轴，不是取值后缀
		if kind == "xpath" && i > 0 && s[i-1] == '/' {
			return -1
		}
		if _, ok := asGetter(s[i:]); ok {
			return i
		}
	}
	return -1
}

func (d *Doc) selectCSS(n node, sel string) []node {
	if n.js {
		return nil
	}
	root := n.h
	if root == nil {
		root = d.root
	}
	if root == nil {
		return nil
	}
	matcher, err := cascadia.Compile(sel)
	if err != nil {
		return nil
	}
	matched := matcher.MatchAll(root)
	if len(matched) == 0 && root != d.root && root.Parent != nil {
		// 部分规则会从列表项向上找父级，退一步用整篇文档兜底
		matched = matcher.MatchAll(d.root)
	}
	out := make([]node, 0, len(matched))
	for _, m := range matched {
		out = append(out, node{doc: d, h: m})
	}
	return out
}

func (d *Doc) selectXPath(n node, exprStr string) []node {
	if n.js {
		return nil
	}
	root := n.h
	if root == nil {
		root = d.root
	}
	if root == nil {
		return nil
	}
	expr, err := xpath.Compile(exprStr)
	if err != nil {
		return nil
	}
	nav := htmlquery.CreateXPathNavigator(root)

	// text() / @attr 这类表达式返回的是字符串而不是节点集，Evaluate 能一并处理
	switch val := expr.Evaluate(nav).(type) {
	case string:
		return []node{{doc: d, j: val, js: true}}
	case float64:
		return []node{{doc: d, j: strconv.FormatFloat(val, 'f', -1, 64), js: true}}
	case bool:
		return []node{{doc: d, j: strconv.FormatBool(val), js: true}}
	case *xpath.NodeIterator:
		var out []node
		for val.MoveNext() {
			cn := val.Current()
			if hn, ok := cn.(*htmlquery.NodeNavigator); ok {
				// 属性轴上 Current() 仍指回元素，真正的值在 Value()
				if hn.NodeType() == xpath.AttributeNode {
					if s := hn.Value(); s != "" {
						switch strings.ToLower(hn.LocalName()) {
						case "href", "src", "data-src", "data-original", "content":
							s = d.abs(s)
						}
						out = append(out, node{doc: d, j: s, js: true})
					}
					continue
				}
				h := hn.Current()
				if h != nil && h.Type == html.TextNode {
					out = append(out, node{doc: d, j: h.Data, js: true})
					continue
				}
				out = append(out, node{doc: d, h: h})
				continue
			}
			if s := cn.Value(); s != "" {
				out = append(out, node{doc: d, j: s, js: true})
			}
		}
		return out
	}
	return nil
}

func (d *Doc) selectJSON(n node, path string) []node {
	var root any
	if n.js {
		root = n.j
	} else {
		root = d.jsonRoot()
	}
	if root == nil {
		return nil
	}
	vals := walkJSON(root, path)
	out := make([]node, 0, len(vals))
	for _, v := range vals {
		out = append(out, node{doc: d, j: v, js: true})
	}
	return out
}

// ---------- 取值 ----------

func collectValues(nodes []node, g valueGetter) []string {
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, getValue(n, g))
	}
	return out
}

func getValue(n node, g valueGetter) string {
	if n.js {
		switch g.kind {
		case "text", "textNodes", "ownText", "all", "content":
			return n.str()
		case "html":
			return n.str()
		default:
			return n.str()
		}
	}
	h := n.h
	if h == nil {
		return ""
	}
	switch g.kind {
	case "href":
		return n.doc.abs(attr(h, "href"))
	case "src":
		if v := attr(h, "src"); v != "" {
			return n.doc.abs(v)
		}
		if v := attr(h, "data-src"); v != "" {
			return n.doc.abs(v)
		}
		return n.doc.abs(attr(h, "data-original"))
	case "html", "all", "content":
		return innerHTML(h)
	case "attr":
		return attr(h, g.attr)
	case "ownText":
		return ownText(h)
	case "textNodes":
		return rawText(h)
	default:
		return text(h)
	}
}

// abs 把相对地址补成绝对地址；没有基准地址时原样返回。
func (d *Doc) abs(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || d.Base == "" {
		return ref
	}
	return ResolveURL(d.Base, ref)
}

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

// innerHTML 输出节点内部的原始 HTML。
func innerHTML(n *html.Node) string {
	var buf bytes.Buffer
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		_ = html.Render(&buf, c)
	}
	return buf.String()
}

// text 输出块级结构感知的纯文本：br / p / div 边界折成换行。
func text(n *html.Node) string {
	var b strings.Builder
	writeText(n, &b)
	return cleanText(b.String())
}

func writeText(n *html.Node, b *strings.Builder) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch c.Type {
		case html.TextNode:
			b.WriteString(c.Data)
		case html.ElementNode:
			switch c.Data {
			case "script", "style", "noscript", "iframe":
				continue
			case "br":
				b.WriteString("\n")
			case "p", "div", "li", "tr", "section", "article", "blockquote", "h1", "h2", "h3", "h4", "h5", "h6":
				b.WriteString("\n")
				writeText(c, b)
				b.WriteString("\n")
			default:
				writeText(c, b)
			}
		}
	}
}

// ownText 只取直接文本子节点。
func ownText(n *html.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		}
	}
	return cleanText(b.String())
}

// rawText 取全部文本节点，保留原样空白。
func rawText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.TextNode {
				b.WriteString(c.Data)
			} else if c.Type == html.ElementNode {
				switch c.Data {
				case "script", "style":
				default:
					walk(c)
				}
			}
		}
	}
	walk(n)
	return b.String()
}

// cleanText 折叠空白：行内空格合并，连续空行压成一行。
func cleanText(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	blank := false
	for _, ln := range lines {
		ln = strings.Join(strings.Fields(ln), " ")
		if ln == "" {
			if blank || len(out) == 0 {
				continue
			}
			blank = true
			out = append(out, "")
			continue
		}
		blank = false
		out = append(out, ln)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

// CollapseSpace 把多行文本压成一行，搜索结果里的书名作者用它。
func CollapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func trimEmpty(vals []string) []string {
	out := vals[:0]
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	return out
}

func applyRegex(vals []string, r *regexRule) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		out = append(out, r.apply(v))
	}
	return out
}

func replaceAllString(re *regexp.Regexp, s, repl string) string {
	return re.ReplaceAllString(s, repl)
}

func replaceFirstString(re *regexp.Regexp, s, repl string) string {
	loc := re.FindStringSubmatchIndex(s)
	if loc == nil {
		return s
	}
	return s[:loc[0]] + string(re.ExpandString(nil, repl, s, loc)) + s[loc[1]:]
}

func compactJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return string(raw)
	}
	return buf.String()
}
