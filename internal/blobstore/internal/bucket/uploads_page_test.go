//go:build integration

package bucket

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestIncompleteUploadsPageBoundsRequestAndSkipsDuplicateKeys(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			return
		}
		calls++
		if r.URL.Query().Get("max-uploads") != "2" || r.URL.Query().Get("prefix") != "assets/" {
			t.Errorf("unbounded request: %s", r.URL)
		}
		var response struct {
			XMLName            xml.Name `xml:"ListMultipartUploadsResult"`
			IsTruncated        bool
			NextKeyMarker      string
			NextUploadIDMarker string `xml:"NextUploadIdMarker"`
			Uploads            []struct {
				Key      string
				UploadID string `xml:"UploadId"`
			} `xml:"Upload"`
		}
		if calls == 1 {
			if r.URL.Query().Get("key-marker") != "" {
				t.Error("unexpected initial marker")
			}
			response.IsTruncated = true
			response.NextKeyMarker, response.NextUploadIDMarker = "assets/a", "2"
			response.Uploads = append(response.Uploads, struct {
				Key      string
				UploadID string `xml:"UploadId"`
			}{"assets/a", "1"}, struct {
				Key      string
				UploadID string `xml:"UploadId"`
			}{"assets/a", "2"})
		} else {
			if r.URL.Query().Get("key-marker") != "assets/a" || r.URL.Query().Get("upload-id-marker") != "" {
				t.Errorf("cursor did not skip entire key: %s", r.URL)
			}
			response.Uploads = append(response.Uploads, struct {
				Key      string
				UploadID string `xml:"UploadId"`
			}{"assets/b", "3"})
		}
		w.Header().Set("Content-Type", "application/xml")
		if err := xml.NewEncoder(w).Encode(response); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	store, err := Open(t.Context(), Access{Endpoint: server.URL, Name: "artifacts", Region: "us-east-1", Key: "key", Secret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	keys, next, err := store.IncompleteUploadsPage(t.Context(), "assets", "", 2)
	if err != nil || !reflect.DeepEqual(keys, []string{"assets/a"}) || next != "assets/a" || calls != 1 {
		t.Fatalf("%v %q %v calls=%d", keys, next, err, calls)
	}
	keys, next, err = store.IncompleteUploadsPage(t.Context(), "assets", next, 2)
	if err != nil || !reflect.DeepEqual(keys, []string{"assets/b"}) || next != "" || calls != 2 {
		t.Fatalf("%v %q %v calls=%d", keys, next, err, calls)
	}
}
