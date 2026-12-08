// Package sharelink 从「一段随便什么文本」里抠出网盘分享。
//
// 输入可能是 Telegram 频道的一条帖子、群里转发的三行式书单、别人贴的
// 「《书名》+链接+提取码」，输出是一条条 {链接, 提取码, 书名, 网盘类型}。
// 这里只做抽取，不做入库：能收不能收、收进哪张表由上层决定。
package sharelink

import (
	"net/url"
	"regexp"
	"strings"
)

// URLRe 只认我们能转存的网盘。宁可漏一条，也不要把乱七八糟的链接塞进库里
// ——搜出来一条点不动的卡，比搜不到更伤。
var URLRe = regexp.MustCompile(`https?://(?:pan\.quark\.cn|pan\.baidu\.com|www\.aliyundrive\.com|www\.alipan\.com|115\.com|115cdn\.com)/s/[A-Za-z0-9_\-]+(?:\?[^\s"'<>，。、）)】]*)?`)

// QuarkURLRe 单独给「手工导入只收夸克」那条路径用。
var QuarkURLRe = regexp.MustCompile(`https?://pan\.quark\.cn/s/[A-Za-z0-9_\-]+(?:\?[^\s"'<>，。、）)】]*)?`)

var (
	pathIDRe   = regexp.MustCompile(`^/s/([A-Za-z0-9_\-]+)`)
	passcodeRe = regexp.MustCompile(`(?:提取码|访问码|提取碼|密码|code)\s*[:：=]?\s*([A-Za-z0-9]{4,8})`)
)

// Found 是一条抽出来的分享。
type Found struct {
	URL       string
	Passcode  string
	DriveType string
	Title     string
	Raw       string // 命中的那几行，出问题时能对着日志说清是哪个帖子
}

// DriveOf 按域名判断网盘类型，不认识的返回空。
func DriveOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	h := strings.ToLower(u.Host)
	switch {
	case strings.Contains(h, "quark.cn"):
		return "quark"
	case strings.Contains(h, "baidu.com"):
		return "baidu"
	case strings.Contains(h, "aliyundrive.com"), strings.Contains(h, "alipan.com"):
		return "aliyun"
	case strings.Contains(h, "115.com"), strings.Contains(h, "115cdn.com"):
		return "115"
	}
	return ""
}

// Canonical 把链接洗成「只留 /s/<id>」的形态，顺带吃掉 ?pwd=/password= 里的提取码。
// 频道里的链接普遍带一堆跟踪参数（entry、share_token），不洗掉就会同一份文件
// 被当成好几条不同分享。
func Canonical(raw string) (string, string) {
	u := strings.TrimRight(strings.TrimSpace(raw), ".,，。;；)）]】\"'、")
	parsed, err := url.Parse(u)
	if err != nil || parsed.Host == "" {
		return "", ""
	}
	q := parsed.Query()
	pwd := firstNonEmpty(q.Get("pwd"), q.Get("password"), q.Get("passcode"), q.Get("code"))
	m := pathIDRe.FindStringSubmatch(parsed.Path)
	if m == nil {
		return "", ""
	}
	parsed.Path = "/s/" + m[1]
	parsed.RawQuery = ""
	parsed.Fragment = ""
	parsed.RawPath = ""
	return parsed.String(), pwd
}

// Extract 扫一遍文本，返回所有能认出来的分享（按链接去重，保留首次出现的顺序）。
//
// 提取码和书名的取法，按「越近越可信」排：
//   - 提取码：链接自带 ?pwd= > 同一行 > 后面两行里「提取码: xxxx」
//   - 书名：《书名》> 同一行链接左侧的文字 > 上面最近的标题行
func Extract(text string) []Found {
	text = normalizeText(text)
	if strings.TrimSpace(text) == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	seen := make(map[string]bool, 4)
	var out []Found

	for i, line := range lines {
		idxs := URLRe.FindAllStringIndex(line, -1)
		for _, idx := range idxs {
			raw := line[idx[0]:idx[1]]
			link, pwd := Canonical(raw)
			if link == "" || seen[link] {
				continue
			}
			drive := DriveOf(link)
			if drive == "" {
				continue
			}
			seen[link] = true

			rest := strings.TrimSpace(line[:idx[0]] + " " + line[idx[1]:])
			f := Found{URL: link, DriveType: drive, Passcode: pwd}
			if f.Passcode == "" {
				if _, code := SplitTitleCode(rest); code != "" {
					f.Passcode = code
				}
			}
			if f.Passcode == "" {
				f.Passcode = passcodeNear(lines, i)
			}
			f.Title = titleNear(lines, i, rest)
			f.Raw = Trim(joinNear(lines, i))
			out = append(out, f)
		}
	}
	return out
}

// titleNear 找书名。先看同一行剩下的文字，再往上找《》，再往上取最近一行像标题的。
func titleNear(lines []string, i int, rest string) string {
	if t := CleanTitle(rest); t != "" && !isNoiseLine(t) {
		return t
	}
	// 往上找带《》的（帖子习惯把书名放第一行，链接放后面）
	for j := i; j >= 0 && j >= i-8; j-- {
		if k := strings.Index(lines[j], "《"); k >= 0 {
			if t := CleanTitle(lines[j]); t != "" {
				return t
			}
		}
	}
	for j := i - 1; j >= 0 && j >= i-4; j-- {
		l := strings.TrimSpace(lines[j])
		if l == "" || URLRe.MatchString(l) || passcodeRe.MatchString(l) || isNoiseLine(l) {
			continue
		}
		if t := CleanTitle(l); t != "" && !isNoiseLine(t) {
			return t
		}
	}
	return ""
}

// passcodeNear 在链接后面两行里找「提取码：xxxx」。
func passcodeNear(lines []string, i int) string {
	for j := i; j < len(lines) && j <= i+2; j++ {
		if m := passcodeRe.FindStringSubmatch(lines[j]); m != nil {
			return m[1]
		}
	}
	return ""
}

func joinNear(lines []string, i int) string {
	from, to := i-1, i+2
	if from < 0 {
		from = 0
	}
	if to > len(lines)-1 {
		to = len(lines) - 1
	}
	return strings.Join(lines[from:to+1], " / ")
}

// CleanTitle 把「【今日更新】《诡秘之主》txt 全本+精校 作者：乌贼」洗成「诡秘之主」。
// 搜索是靠书名匹配的，标题里带一堆后缀就会和书源结果对不上、变成两张卡。
func CleanTitle(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// 频道里常见的排版是「标题：xxx [分类]」：前缀和尾部方括号都不是书名。
	// 不剥的话，入库标题会变成「标题 真希望我20几岁就知道的人性诡计 [成功励志]」，
	// 卡片上难看，和书源并卡时也更容易错位。
	if strings.HasPrefix(s, "标题") {
		s = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(s[len("标题"):]), "：: 　"))
		if i := strings.LastIndex(s, "["); i > 0 && strings.HasSuffix(strings.TrimSpace(s), "]") {
			if len([]rune(s[i:])) <= 12 { // 只认短的分类标签，别切掉书名里真正的方括号段
				s = strings.TrimSpace(s[:i])
			}
		}
	}
	// 行尾的短方括号基本都是分类标签：「[小说文学]」「[套装合集]」，不是书名的一部分。
	// 只在「短」才剥，避免把书名里真正的方括号段切掉。
	if i := strings.LastIndex(s, "["); i > 0 && strings.HasSuffix(strings.TrimSpace(s), "]") {
		if len([]rune(s[i:])) <= 12 {
			s = strings.TrimSpace(s[:i])
		}
	}
	// 整行都是元信息（「作者：乌贼」「大小：120MB」），不是书名
	for _, p := range []string{"作者", "大小", "简介", "格式", "标签", "分类"} {
		if strings.HasPrefix(s, p) {
			return ""
		}
	}
	if i, j := strings.Index(s, "《"), strings.LastIndex(s, "》"); i >= 0 && j > i {
		s = s[i+len("《") : j]
	}
	// 去掉行首的装饰括号（可能叠好几层）
	for k := 0; k < 3; k++ {
		t := strings.TrimSpace(s)
		trimmed := false
		for _, pair := range [][2]string{{"【", "】"}, {"[", "]"}} {
			if strings.HasPrefix(t, pair[0]) {
				if end := strings.Index(t, pair[1]); end > 0 {
					s = strings.TrimSpace(t[end+len(pair[1]):])
					trimmed = true
					break
				}
			}
		}
		if !trimmed {
			break
		}
	}
	noise := map[string]bool{
		"txt": true, "epub": true, "pdf": true, "mobi": true, "azw3": true,
		"下载": true, "完结": true, "全本": true, "全集": true, "精校": true,
		"番外": true, "无删减": true, "格式": true, "链接": true, "更新": true,
		"完整版": true, "免费": true, "合集": true, "整理": true,
	}
	fields := strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case ' ', '\t', '\u3000', '+', '|', '｜', '·', '/', '，', ',', '、', ':', '：', '-', '_', '～', '~':
			return true
		}
		return false
	})
	keep := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		lf := strings.ToLower(f)
		if noise[lf] {
			continue
		}
		// 「作者：乌贼」「大小：120MB」这类元信息不是书名
		if strings.HasPrefix(lf, "作者") || strings.HasPrefix(lf, "大小") ||
			strings.HasPrefix(lf, "格式") || strings.HasPrefix(lf, "简介") {
			continue
		}
		if isSizeToken(lf) {
			continue
		}
		keep = append(keep, f)
	}
	out := strings.TrimSpace(strings.Join(keep, " "))
	out = strings.Trim(out, " -_|｜·,，.。:：")
	return Trim(out)
}

// SplitTitleCode 从「书名 提取码 abcd」「书名 | abcd」这类文字里拆出书名和提取码。
func SplitTitleCode(s string) (string, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ""
	}
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '|' || r == '\t' || r == '，' || r == ',' || r == '｜'
	})
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			clean = append(clean, p)
		}
	}
	code := ""
	if n := len(clean); n > 1 {
		if last := clean[n-1]; IsPasscode(last) {
			code = last
			clean = clean[:n-1]
		}
	}
	title := strings.Join(clean, " ")
	if m := passcodeRe.FindStringSubmatch(title); m != nil {
		code = m[1]
		title = strings.TrimSpace(strings.Replace(title, m[0], "", 1))
	}
	return strings.TrimSpace(title), code
}

// IsPasscode 判断一段文字像不像提取码：4–8 位纯字母数字。
func IsPasscode(s string) bool {
	if len(s) < 4 || len(s) > 8 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// TitleFromURL 没找到书名时的兜底：拿链接 id 拼一个，至少不是空标题。
func TitleFromURL(raw string) string {
	u, _ := url.Parse(strings.TrimSpace(raw))
	if u != nil {
		if m := pathIDRe.FindStringSubmatch(u.Path); m != nil {
			return "分享 " + m[1]
		}
	}
	return "未命名分享"
}

// Trim 截断过长的文本，用于落库或日志。
func Trim(s string) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > 120 {
		return string([]rune(s)[:120]) + "…"
	}
	return s
}

func isNoiseLine(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return true
	}
	// 「链接」「下载地址」这种纯标签行
	t = strings.TrimRight(t, "：: ")
	switch t {
	case "链接", "地址", "下载", "提取码", "书名", "书名：", "点击", "点此":
		return true
	}
	return len([]rune(t)) < 2
}

func isSizeToken(s string) bool {
	if len(s) < 3 {
		return false
	}
	unit := ""
	switch {
	case strings.HasSuffix(s, "mb"), strings.HasSuffix(s, "gb"), strings.HasSuffix(s, "kb"):
		unit = s[len(s)-2:]
	case strings.HasSuffix(s, "m"), strings.HasSuffix(s, "g"):
		unit = s[len(s)-1:]
	}
	if unit == "" {
		return false
	}
	num := s[:len(s)-len(unit)]
	num = strings.TrimRight(num, " ")
	for _, r := range num {
		if !(r >= '0' && r <= '9' || r == '.' || r == '～' || r == '~') {
			return false
		}
	}
	return num != ""
}

func normalizeText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = strings.ReplaceAll(s, "\u200b", "")
	return s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
