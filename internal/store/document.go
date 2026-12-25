package store

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/weya3701/InfraLens/internal/model"
)

// MaxDocument matches the 4 MiB limit of the offline editor.
const MaxDocument = 4 << 20

// ValidationError carries the model report when a document cannot be saved.
type ValidationError struct {
	Report model.Report
}

func (e *ValidationError) Error() string { return "文件驗證失敗" }

// prepare decodes a JSON document, writes the customer name and machine code
// from the database into it (the tables are the source of truth), validates it
// and returns canonical JSON plus its schemaVersion.
func prepare(customer, code string, raw []byte) ([]byte, string, error) {
	if len(raw) > MaxDocument {
		return nil, "", &ValidationError{Report: model.Report{Issues: []model.Issue{{Code: "V01", Message: "文件超過 4 MiB"}}}}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var d model.Document
	if dec.Decode(&d) != nil || d == nil || dec.Decode(new(any)) != io.EOF {
		return nil, "", &ValidationError{Report: model.Report{Issues: []model.Issue{{Code: "V01", Message: "文件格式錯誤"}}}}
	}
	if m, ok := d["machine"].(map[string]any); ok {
		m["customer"] = customer
		m["id"] = code
	}
	report := model.Analyze(d)
	if report.Invalid() {
		return nil, "", &ValidationError{Report: report}
	}
	out, err := json.Marshal(d)
	if err != nil || len(out) > MaxDocument {
		return nil, "", &ValidationError{Report: model.Report{Issues: []model.Issue{{Code: "V01", Message: "文件序列化失敗或超過 4 MiB"}}}}
	}
	version, _ := d["schemaVersion"].(string)
	return out, version, nil
}
