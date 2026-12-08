package main

import (
	"strings"
	"testing"
)

func TestDecodeLogPage_DecodesOnlyRequestedRecords(t *testing.T) {
	input := "not decoded before page\n" + `{"type":"output","text":"selected"}` + "\nnot decoded after page\n"
	records, err := decodeLogPage(strings.NewReader(input), 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Text != "selected" {
		t.Fatalf("decoded page = %+v", records)
	}
}
