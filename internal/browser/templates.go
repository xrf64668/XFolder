package browser

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"xfolder/internal/fileops"
)

type FileTemplate struct {
	Name     string `json:"name"`
	Filename string `json:"filename"`
	Encoding string `json:"encoding"`
	Text     string `json:"text"`
	Source   string `json:"source"`
}

type TemplateView struct {
	FileTemplate
	SuggestedName string `json:"suggestedName"`
}

var dateVariable = regexp.MustCompile(`\$date\(([^()]*)\)`)
var dateFormatTokens = strings.NewReplacer("yyyy", "2006", "yy", "06", "MM", "01", "dd", "02", "HH", "15", "mm", "04", "ss", "05")

func filenameAt(pattern string, now time.Time) string {
	return dateVariable.ReplaceAllStringFunc(pattern, func(variable string) string {
		format := dateVariable.FindStringSubmatch(variable)[1]
		return now.Format(dateFormatTokens.Replace(format))
	})
}

func (state diskState) fileTemplates() []FileTemplate {
	if state.Templates != nil {
		return *state.Templates
	}
	return []FileTemplate{
		{Name: "纯文本", Filename: "新建文档.txt", Encoding: "utf8"},
		{Name: "Markdown", Filename: "笔记 $date(yyyy-MM-dd).md", Encoding: "utf8", Text: "# 笔记\n\n"},
	}
}

func (w *Workspace) FileTemplates() ([]TemplateView, error) {
	state, err := w.store.read()
	if err != nil {
		return nil, err
	}
	items := state.fileTemplates()
	views := make([]TemplateView, 0, len(items))
	now := time.Now()
	for _, template := range items {
		views = append(views, TemplateView{FileTemplate: template, SuggestedName: filenameAt(template.Filename, now)})
	}
	return views, nil
}

func (w *Workspace) SaveFileTemplate(previous string, template FileTemplate) error {
	template.Name = strings.TrimSpace(template.Name)
	if template.Name == "" || template.Filename == "" {
		return errors.New("template name and file name are required")
	}
	if name := filenameAt(template.Filename, time.Now()); !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
		return errors.New("template filename must be a single file name")
	}
	if template.Source != "" {
		if !filepath.IsAbs(template.Source) {
			return errors.New("template file path must be absolute")
		}
		info, err := os.Lstat(template.Source)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("template must be a regular file")
		}
	} else if _, err := encodeTemplateText("", template.Encoding); err != nil {
		return err
	}
	_, err := w.store.update(func(state *diskState) error {
		items := state.fileTemplates()
		found := -1
		for index, item := range items {
			if item.Name == previous {
				found = index
			} else if item.Name == template.Name {
				return errors.New("a template with this name already exists")
			}
		}
		if previous == "" {
			items = append(items, template)
		} else {
			if found < 0 {
				return errors.New("template was removed in another window")
			}
			items[found] = template
		}
		state.Templates = &items
		return nil
	})
	return err
}

func (w *Workspace) RemoveFileTemplate(name string) error {
	_, err := w.store.update(func(state *diskState) error {
		items := slices.DeleteFunc(state.fileTemplates(), func(item FileTemplate) bool { return item.Name == name })
		state.Templates = &items
		return nil
	})
	return err
}

func (w *Workspace) applyFileTemplate(request *fileops.Request, name string) error {
	if name == "" {
		return nil
	}
	state, err := w.store.read()
	if err != nil {
		return err
	}
	for _, template := range state.fileTemplates() {
		if template.Name != name {
			continue
		}
		if request.NewName == "" {
			request.NewName = filenameAt(template.Filename, time.Now())
		}
		request.TemplatePath = template.Source
		if template.Source == "" {
			request.Content, err = encodeTemplateText(template.Text, template.Encoding)
		}
		return err
	}
	return fmt.Errorf("template %q was not found", name)
}

func encodeTemplateText(text, encoding string) ([]byte, error) {
	switch encoding {
	case "utf8":
		return []byte(text), nil
	case "utf8-bom":
		return append([]byte{0xef, 0xbb, 0xbf}, text...), nil
	case "utf16le", "utf16be":
		var order binary.ByteOrder = binary.LittleEndian
		if encoding == "utf16be" {
			order = binary.BigEndian
		}
		chars := utf16.Encode([]rune(text))
		data := make([]byte, 2+len(chars)*2)
		order.PutUint16(data, 0xfeff)
		for i, char := range chars {
			order.PutUint16(data[2+i*2:], char)
		}
		return data, nil
	default:
		return nil, fmt.Errorf("unknown template encoding %q", encoding)
	}
}
