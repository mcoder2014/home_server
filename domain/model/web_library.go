package model

import (
	"encoding/json"
	"errors"
)

type EntryTitle struct {
	Text    string `json:"entry_title"`
	Version int    `json:"title_version"`
	Reason  string `json:"title_reason,omitempty"`
}

func (r *WebProjectRelease) EntryTitle() (EntryTitle, error) {
	var title EntryTitle
	if r.Extra == "" {
		return title, nil
	}
	err := json.Unmarshal([]byte(r.Extra), &title)
	return title, err
}

// Only merge title fields so existing metadata (including unknown keys) survives backfill.
func (r *WebProjectRelease) SetEntryTitle(title EntryTitle) error {
	values := make(map[string]json.RawMessage)
	if r.Extra != "" {
		if err := json.Unmarshal([]byte(r.Extra), &values); err != nil {
			return err
		}
		if values == nil {
			return errors.New("null release extra")
		}
	}
	for k, v := range map[string]interface{}{"entry_title": title.Text, "title_version": title.Version, "title_reason": title.Reason} {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		values[k] = raw
	}
	b, err := json.Marshal(values)
	if err != nil {
		return err
	}
	r.Extra = string(b)
	return nil
}
