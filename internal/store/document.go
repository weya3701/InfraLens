package store

import (
	"bytes"
	"crypto/sha256"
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

func invalid(msg string) error {
	return &ValidationError{Report: model.Report{Issues: []model.Issue{{Code: "V01", Message: msg}}}}
}

// decode parses stored or submitted JSON and upgrades it to the current format.
// Stored rows are never rewritten; older formats are converted when read.
func decode(raw []byte) (model.Document, error) {
	d, _, err := decodeDoc(raw)
	return d, err
}

// decodeDoc is decode that also reports whether the document predates the
// central resource catalog, so its embedded resources must be imported.
func decodeDoc(raw []byte) (model.Document, bool, error) {
	if len(raw) > MaxDocument {
		return nil, false, invalid("文件超過 4 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var d model.Document
	if dec.Decode(&d) != nil || d == nil || dec.Decode(new(any)) != io.EOF {
		return nil, false, invalid("文件格式錯誤")
	}
	legacy := model.Legacy(d)
	d, _, err := model.Upgrade(d)
	if err != nil {
		return nil, false, invalid(err.Error())
	}
	return d, legacy, nil
}

// upgraded returns stored JSON in the current format for clients.
func upgraded(raw []byte) (json.RawMessage, error) {
	d, err := decode(raw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(d)
}

// prepare writes the customer name and machine code from the database into the
// document (the tables are the source of truth), validates it and returns
// canonical JSON plus its schemaVersion.
func prepare(customer, code string, d model.Document) ([]byte, string, error) {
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
		return nil, "", invalid("文件序列化失敗或超過 4 MiB")
	}
	version, _ := d["schemaVersion"].(string)
	return out, version, nil
}

// checksum is SHA-256 over canonical JSON (Go's encoding with sorted keys).
// Reading a revision re-encodes the stored JSONB the same way to verify it.
func checksum(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	canonical, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(canonical)
	return sum[:], nil
}
