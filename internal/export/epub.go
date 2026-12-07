package export

// EPUB 3 打包：手写 zip，不引第三方依赖。
// 关键点：mimetype 必须是第一个条目且用 Store（不压缩），否则不少阅读器直接判定不是 EPUB。

import (
	"archive/zip"
	"fmt"
	"html"
	"io"
	"strings"
	"time"
)

// EPUB 按 EPUB 3 规范写出：mimetype → META-INF/container.xml → content.opf → nav.xhtml → 章节。
func EPUB(w io.Writer, b Book, chapters []Chapter) error {
	zw := zip.NewWriter(w)
	defer zw.Close()

	// 1. mimetype：必须第一个、必须 Store
	mw, err := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	if err != nil {
		return err
	}
	if _, err := mw.Write([]byte("application/epub+zip")); err != nil {
		return err
	}

	// 2. container.xml
	if err := writeFile(zw, "META-INF/container.xml", `<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>
`); err != nil {
		return err
	}

	id := fmt.Sprintf("urn:booksaver:%x", time.Now().UnixNano())

	// 3. content.opf：manifest + spine
	var manifest, spine, navLis strings.Builder
	for i, ch := range chapters {
		n := i + 1
		file := ChapterFile(n)
		fmt.Fprintf(&manifest, `    <item id="c%d" href="%s" media-type="application/xhtml+xml"/>
`, n, file)
		fmt.Fprintf(&spine, `    <itemref idref="c%d"/>
`, n)
		fmt.Fprintf(&navLis, `      <li><a href="%s">%s</a></li>
`, file, html.EscapeString(strings.TrimSpace(ch.Title)))
	}

	opf := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="bookid" xml:lang="zh-CN">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:identifier id="bookid">%s</dc:identifier>
    <dc:title>%s</dc:title>
    <dc:language>zh-CN</dc:language>
    <dc:creator>%s</dc:creator>
    <dc:description>%s</dc:description>
    <dc:source>booksaver</dc:source>
    <meta property="dcterms:modified">%s</meta>
  </metadata>
  <manifest>
    <item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>
    <item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>
    <item id="css" href="style.css" media-type="text/css"/>
%s  </manifest>
  <spine toc="ncx">
%s  </spine>
</package>
`, id, html.EscapeString(b.Title), html.EscapeString(b.Author), html.EscapeString(strings.TrimSpace(b.Intro)),
		time.Now().UTC().Format("2006-01-02T15:04:05Z"), indent(manifest.String(), 4), spine.String())

	if err := writeFile(zw, "OEBPS/content.opf", opf); err != nil {
		return err
	}

	// 4. nav.xhtml（EPUB3 目录）
	nav := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops" xml:lang="zh-CN" lang="zh-CN">
<head><meta charset="utf-8"/><title>目录</title></head>
<body>
  <nav epub:type="toc" id="toc">
    <h1>目录</h1>
    <ol>
%s    </ol>
  </nav>
</body>
</html>
`, navLis.String())
	if err := writeFile(zw, "OEBPS/nav.xhtml", nav); err != nil {
		return err
	}

	// 5. toc.ncx（EPUB2 兼容，老阅读器认这个）
	var points strings.Builder
	for i, ch := range chapters {
		n := i + 1
		fmt.Fprintf(&points, `    <navPoint id="np%d" playOrder="%d">
      <navLabel><text>%s</text></navLabel>
      <content src="%s"/>
    </navPoint>
`, n, n, html.EscapeString(strings.TrimSpace(ch.Title)), ChapterFile(n))
	}
	ncx := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1" xml:lang="zh-CN">
  <head>
    <meta name="dtb:uid" content="%s"/>
    <meta name="dtb:depth" content="1"/>
  </head>
  <docTitle><text>%s</text></docTitle>
  <navMap>
%s  </navMap>
</ncx>
`, id, html.EscapeString(b.Title), points.String())
	if err := writeFile(zw, "OEBPS/toc.ncx", ncx); err != nil {
		return err
	}

	if err := writeFile(zw, "OEBPS/style.css", epubCSS); err != nil {
		return err
	}

	// 6. 章节正文
	for i, ch := range chapters {
		n := i + 1
		if err := writeFile(zw, "OEBPS/"+ChapterFile(n), chapterXHTML(ch.Title, paragraphs(ch.Content))); err != nil {
			return err
		}
	}
	return nil
}

func writeFile(zw *zip.Writer, name, content string) error {
	f, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, content)
	return err
}

func indent(s string, n int) string {
	pad := strings.Repeat(" ", n)
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, ln := range lines {
		lines[i] = pad + ln
	}
	return strings.Join(lines, "\n") + "\n"
}
