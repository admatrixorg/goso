// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package builtin

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mqglobal/goso/gateway/internal/connector"
)

type pptxSlide struct {
	Title   string   `json:"title"`
	Bullets []string `json:"bullets"`
}

func invokeCreatePPTX(ctx context.Context, args map[string]any) (*connector.InvokeResult, error) {
	if !workspaceConfigured() {
		return notConfigured(ToolCreatePPTX), nil
	}
	path := pathArg(args)
	if path == "" {
		path = fmt.Sprintf("presentation-%d.pptx", time.Now().Unix())
	}
	if !strings.HasSuffix(strings.ToLower(path), ".pptx") {
		path += ".pptx"
	}
	abs, rel, err := jailPath(ctx, path)
	if err != nil {
		return mapFSErr(ToolCreatePPTX, err), nil
	}
	root, err := workspaceAbs(ctx)
	if err != nil {
		return mapFSErr(ToolCreatePPTX, err), nil
	}
	dir := filepath.Dir(abs)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return toolErr(ToolCreatePPTX, "error", "mkdir failed"), nil
	}
	if err := confineUnder(root, abs); err != nil {
		return mapFSErr(ToolCreatePPTX, err), nil
	}
	data, slides, err := buildPPTX(args)
	if err != nil {
		return toolErr(ToolCreatePPTX, "error", err.Error()), nil
	}
	if err := os.WriteFile(abs, data, 0o644); err != nil {
		return toolErr(ToolCreatePPTX, "error", "write failed"), nil
	}
	return &connector.InvokeResult{
		Tool: ToolCreatePPTX, Connector: ConnectorName, Status: "ok",
		Content: map[string]any{"path": rel, "bytes": len(data), "slides": slides},
	}, nil
}

func buildPPTX(args map[string]any) ([]byte, []pptxSlide, error) {
	slides := parseSlides(args)
	if len(slides) == 0 {
		return nil, nil, fmt.Errorf("slides are required")
	}
	if len(slides) > 50 {
		slides = slides[:50]
	}
	buf := new(bytes.Buffer)
	zw := zip.NewWriter(buf)
	add := func(name, body string) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write([]byte(body))
		return err
	}
	overrides := make([]string, 0, len(slides))
	rels := make([]string, 0, len(slides))
	for i, s := range slides {
		n := i + 1
		overrides = append(overrides, fmt.Sprintf(`<Override PartName="/ppt/slides/slide%d.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.slide+xml"/>`, n))
		rels = append(rels, fmt.Sprintf(`<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide%d.xml"/>`, n, n))
		if err := add(fmt.Sprintf("ppt/slides/slide%d.xml", n), slideXML(s)); err != nil {
			return nil, nil, err
		}
	}
	contentTypes := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/ppt/presentation.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"/>` + strings.Join(overrides, "") + `
</Types>`
	if err := add("[Content_Types].xml", contentTypes); err != nil {
		return nil, nil, err
	}
	if err := add("_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="ppt/presentation.xml"/>
</Relationships>`); err != nil {
		return nil, nil, err
	}
	sldIDs := make([]string, 0, len(slides))
	for i := range slides {
		sldIDs = append(sldIDs, fmt.Sprintf(`<p:sldId id="%d" r:id="rId%d"/>`, 256+i, i+1))
	}
	presentation := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<p:presentation xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main">
<p:sldIdLst>` + strings.Join(sldIDs, "") + `</p:sldIdLst>
<p:sldSz cx="9144000" cy="6858000"/><p:notesSz cx="6858000" cy="9144000"/>
</p:presentation>`
	if err := add("ppt/presentation.xml", presentation); err != nil {
		return nil, nil, err
	}
	presentationRels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + strings.Join(rels, "") + `
</Relationships>`
	if err := add("ppt/_rels/presentation.xml.rels", presentationRels); err != nil {
		return nil, nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), slides, nil
}

func parseSlides(args map[string]any) []pptxSlide {
	var out []pptxSlide
	if raw, ok := args["slides"].([]any); ok {
		for _, item := range raw {
			var s pptxSlide
			if m, ok := item.(map[string]any); ok {
				if v, ok := m["title"].(string); ok {
					s.Title = strings.TrimSpace(v)
				}
				s.Bullets = anyStrings(m["bullets"])
				if len(s.Bullets) == 0 {
					s.Bullets = anyStrings(m["content"])
				}
			} else if text, ok := item.(string); ok {
				s.Title = strings.TrimSpace(text)
			}
			if s.Title == "" && len(s.Bullets) == 0 {
				continue
			}
			if len(s.Bullets) > 20 {
				s.Bullets = s.Bullets[:20]
			}
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		title, _ := stringArg(args, "title")
		content, _ := stringArg(args, "content")
		if strings.TrimSpace(title) != "" || strings.TrimSpace(content) != "" {
			out = append(out, pptxSlide{Title: strings.TrimSpace(title), Bullets: anyStrings(content)})
		}
	}
	return out
}

func anyStrings(v any) []string {
	switch x := v.(type) {
	case string:
		var out []string
		for _, line := range strings.Split(x, "\n") {
			line = strings.TrimSpace(line)
			if line != "" {
				out = append(out, line)
			}
		}
		return out
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	}
	return nil
}

func slideXML(s pptxSlide) string {
	var body strings.Builder
	body.WriteString(`<p:sp><p:nvSpPr><p:cNvPr id="2" name="Title"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="457200" y="274638"/><a:ext cx="8229600" cy="1143000"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr><p:txBody><a:bodyPr/><a:lstStyle/><a:p><a:r><a:rPr lang="en-US" sz="3200" b="1"/><a:t>`)
	body.WriteString(xmlEscape(s.Title))
	body.WriteString(`</a:t></a:r></a:p></p:txBody></p:sp>`)
	if len(s.Bullets) > 0 {
		body.WriteString(`<p:sp><p:nvSpPr><p:cNvPr id="3" name="Content"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="457200" y="1600200"/><a:ext cx="8229600" cy="4525963"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr><p:txBody><a:bodyPr/><a:lstStyle/>`)
		for _, b := range s.Bullets {
			body.WriteString(`<a:p><a:r><a:rPr lang="en-US" sz="2000"/><a:t>`)
			body.WriteString(xmlEscape(b))
			body.WriteString(`</a:t></a:r></a:p>`)
		}
		body.WriteString(`</p:txBody></p:sp>`)
	}
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<p:sld xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main">
<p:cSld><p:spTree><p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="0" cy="0"/><a:chOff x="0" y="0"/><a:chExt cx="0" cy="0"/></a:xfrm></p:grpSpPr>` + body.String() + `</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:sld>`
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func invokeWait(ctx context.Context, args map[string]any) (*connector.InvokeResult, error) {
	ms := 0
	if v, ok := args["ms"]; ok {
		ms = anyIntArg(v, 0)
	}
	if v, ok := args["seconds"]; ok {
		ms = anyIntArg(v, 0) * 1000
	}
	if ms <= 0 {
		return toolErr(ToolWait, "error", "seconds or ms is required"), nil
	}
	if ms > 60000 {
		ms = 60000
	}
	select {
	case <-time.After(time.Duration(ms) * time.Millisecond):
		return &connector.InvokeResult{Tool: ToolWait, Connector: ConnectorName, Status: "ok", Content: map[string]any{"waited_ms": ms}}, nil
	case <-ctx.Done():
		return toolErr(ToolWait, "error", "cancelled"), nil
	}
}

func anyIntArg(v any, def int) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case string:
		var n int
		if _, err := fmt.Sscanf(strings.TrimSpace(x), "%d", &n); err == nil {
			return n
		}
	}
	return def
}
