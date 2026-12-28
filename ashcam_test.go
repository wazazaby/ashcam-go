package ashcam

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// server answers every request with the next of its responses, the last one
// being repeated, and records what it received.
type server struct {
	responses []response
	requests  []*http.Request
	bodies    []string
}

type response struct {
	status int
	body   string
}

func newTestClient(t *testing.T, responses ...response) (*Client, *server) {
	t.Helper()

	srv := &server{responses: responses}
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		res := srv.responses[min(len(srv.requests), len(srv.responses)-1)]
		srv.requests = append(srv.requests, r)
		srv.bodies = append(srv.bodies, string(data))
		w.WriteHeader(cmp.Or(res.status, http.StatusOK))
		w.Write([]byte(res.body))
	}))
	t.Cleanup(httpSrv.Close)

	return NewClient(WithBaseURL(httpSrv.URL), WithCredentials("user", "pass")), srv
}

func equalJSON(t *testing.T, want, got string) {
	t.Helper()

	var w, g any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("invalid wanted JSON: %v", err)
	}
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("invalid JSON %q: %v", got, err)
	}
	if !reflect.DeepEqual(w, g) {
		t.Errorf("got JSON %s, want %s", got, want)
	}
}

func TestRequestPaths(t *testing.T) {
	since := time.Unix(1700000000, 0)
	until := time.Unix(1750000000, 0)

	tests := []struct {
		name   string
		call   func(*Client) error
		target string
		// method defaults to GET when empty.
		method string
	}{{
		name: "images",
		call: func(c *Client) error {
			_, err := c.Images(t.Context(), "redoubt-2", ImageQuery{Until: until})
			return err
		},
		target: "/imageApi/webcam/redoubt-2/0/1750000000/newestFirst/0",
	}, {
		name: "images with a limit",
		call: func(c *Client) error {
			_, err := c.Images(t.Context(), "redoubt-2", ImageQuery{Since: since, Until: until, Limit: 10})
			return err
		},
		target: "/imageApi/webcam/redoubt-2/1700000000/1750000000/newestFirst/10",
	}, {
		// The API answers 500 to oldestFirst with a limit.
		name: "images oldest first",
		call: func(c *Client) error {
			_, err := c.Images(t.Context(), "redoubt-2", ImageQuery{Since: since, Until: until, Limit: 10, OldestFirst: true})
			return err
		},
		target: "/imageApi/webcam/redoubt-2/1700000000/1750000000/oldestFirst/0",
	}, {
		name:   "images of an odd webcam code",
		call:   func(c *Client) error { _, err := c.Images(t.Context(), "a/b c", ImageQuery{Until: until}); return err },
		target: "/imageApi/webcam/a%2Fb%20c/0/1750000000/newestFirst/0",
	}, {
		name:   "recent images",
		call:   func(c *Client) error { _, err := c.RecentImages(t.Context(), 5); return err },
		target: "/imageApi/recent/5",
	}, {
		name:   "interesting images",
		call:   func(c *Client) error { _, err := c.InterestingImages(t.Context(), 0); return err },
		target: "/imageApi/interesting",
	}, {
		name:   "interesting images by days old",
		call:   func(c *Client) error { _, err := c.InterestingImages(t.Context(), 3); return err },
		target: "/imageApi/interesting/3",
	}, {
		name:   "uninteresting images",
		call:   func(c *Client) error { _, err := c.UninterestingImages(t.Context(), 3); return err },
		target: "/imageApi/uninteresting/3",
	}, {
		name:   "set interest",
		call:   func(c *Client) error { _, err := c.SetInterest(t.Context(), "42", Interesting); return err },
		method: http.MethodPut,
		target: "/imageApi/interestingCode/42/V",
	}, {
		name:   "unset interest",
		call:   func(c *Client) error { _, err := c.SetInterest(t.Context(), "42", Uninteresting); return err },
		method: http.MethodPut,
		target: "/imageApi/interestingCode/42/N",
	}, {
		name:   "reset interest",
		call:   func(c *Client) error { _, err := c.SetInterest(t.Context(), "42", UnknownInterest); return err },
		method: http.MethodPut,
		target: "/imageApi/interestingCode/42/U",
	}, {
		name:   "webcam",
		call:   func(c *Client) error { _, err := c.Webcam(t.Context(), "akunIsland-N"); return err },
		target: "/webcamApi/webcam/akunIsland-N",
	}, {
		name:   "webcams",
		call:   func(c *Client) error { _, err := c.Webcams(t.Context()); return err },
		target: "/webcamApi/webcams",
	}, {
		name: "webcams geojson",
		call: func(c *Client) error {
			_, err := c.WebcamsGeoJSON(t.Context(), GeoArea{Lat1: 60, Lat2: 70.5, Long1: -150, Long2: -160})
			return err
		},
		target: "/webcamApi/geojson?lat1=60&lat2=70.5&long1=-150&long2=-160",
	}, {
		name:   "refresh all webcams",
		call:   func(c *Client) error { _, err := c.RefreshAllWebcams(t.Context()); return err },
		method: http.MethodPost,
		target: "/webcamApi/refreshAll",
	}, {
		name: "assign clear image",
		call: func(c *Client) error {
			_, err := c.AssignClearImage(t.Context(), "redoubt-2", "42")
			return err
		},
		target: "/webcamApi/assignClearImage/redoubt-2/42",
	}, {
		name:   "housekeep",
		call:   func(c *Client) error { _, err := c.Housekeep(t.Context()); return err },
		target: "/adminApi/housekeep",
	}, {
		name:   "purge images",
		call:   func(c *Client) error { _, err := c.PurgeImages(t.Context(), 30); return err },
		target: "/adminApi/purgeImages/30",
	}, {
		name:   "mirrors",
		call:   func(c *Client) error { _, err := c.Mirrors(t.Context()); return err },
		target: "/adminApi/mirrors",
	}, {
		name:   "auth check",
		call:   func(c *Client) error { return c.AuthCheck(t.Context()) },
		target: "/authcheck",
	}}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client, srv := newTestClient(t, response{body: "{}"})
			if err := test.call(client); err != nil {
				t.Fatal(err)
			}

			req := srv.requests[0]
			if want := cmp.Or(test.method, http.MethodGet); req.Method != want {
				t.Errorf("got method %s, want %s", req.Method, want)
			}
			if got := req.URL.RequestURI(); got != test.target {
				t.Errorf("got target %s, want %s", got, test.target)
			}
			if user, pass := req.Header.Get("username"), req.Header.Get("password"); user != "user" || pass != "pass" {
				t.Errorf("got credentials %q %q", user, pass)
			}
		})
	}
}

func TestNoCredentialsByDefault(t *testing.T) {
	var header http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header
		w.Write([]byte("{}"))
	}))
	defer srv.Close()

	if _, err := NewClient(WithBaseURL(srv.URL)).Webcams(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := header["Username"]; ok {
		t.Error("credentials header sent without credentials")
	}
	if _, ok := header["Password"]; ok {
		t.Error("credentials header sent without credentials")
	}
}

func TestImagesDefaultsUntilToNow(t *testing.T) {
	client, srv := newTestClient(t, response{body: "{}"})
	before := time.Now().Unix()
	if _, err := client.Images(t.Context(), "redoubt-2", ImageQuery{}); err != nil {
		t.Fatal(err)
	}

	var since, until int64
	if _, err := fmt.Sscanf(srv.requests[0].URL.Path, "/imageApi/webcam/redoubt-2/%d/%d/newestFirst/0", &since, &until); err != nil {
		t.Fatalf("unexpected path %s: %v", srv.requests[0].URL.Path, err)
	}
	if since != 0 || until < before || until > time.Now().Unix() {
		t.Errorf("got range %d to %d", since, until)
	}
}

func TestImagesOldestFirstLimit(t *testing.T) {
	const payload = `{"images":[{"imageId":1},{"imageId":2},{"imageId":3}]}`

	for limit, want := range map[int]int{0: 3, 2: 2, 3: 3, 5: 3} {
		client, _ := newTestClient(t, response{body: payload})
		images, err := client.Images(t.Context(), "redoubt-2", ImageQuery{Limit: limit, OldestFirst: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(images) != want || images[0].ID != 1 {
			t.Errorf("limit %d: got %d images starting at %d, want %d starting at 1", limit, len(images), images[0].ID, want)
		}
	}
}

func TestErrorStatuses(t *testing.T) {
	tests := []struct {
		status int
		body   string
		want   error
	}{
		{http.StatusForbidden, "nope", ErrNotAuthorized},
		{http.StatusUnauthorized, "nope", ErrNotAuthorized},
		{http.StatusNotFound, "nope", ErrNotFound},
		{http.StatusInternalServerError, "", ErrRejected},
		{http.StatusInternalServerError, " \n", ErrRejected},
		{http.StatusInternalServerError, "nope", nil},
		{http.StatusBadRequest, "", nil},
	}

	for _, test := range tests {
		client, srv := newTestClient(t, response{status: test.status, body: test.body})

		_, err := client.Webcams(t.Context())

		apiErr, ok := errors.AsType[*APIError](err)
		if !ok {
			t.Fatalf("status %d: got error %v, want an *APIError", test.status, err)
		}
		if apiErr.StatusCode != test.status || apiErr.Body != strings.TrimSpace(test.body) || apiErr.Method != http.MethodGet {
			t.Errorf("status %d: got %+v", test.status, apiErr)
		}
		if !strings.HasSuffix(apiErr.URL, "/webcamApi/webcams") || !strings.Contains(err.Error(), apiErr.URL) {
			t.Errorf("status %d: got URL %q in %q", test.status, apiErr.URL, err)
		}
		for _, target := range []error{ErrNotAuthorized, ErrNotFound, ErrRejected} {
			if got := errors.Is(err, target); got != (target == test.want) {
				t.Errorf("status %d body %q: errors.Is(%v) = %t", test.status, test.body, target, got)
			}
		}
		if len(srv.requests) != 1 {
			t.Errorf("status %d: %d requests, a final answer must not be retried", test.status, len(srv.requests))
		}
	}
}

func TestReadsRetry(t *testing.T) {
	outage := response{status: 522, body: "error code: 522"}

	t.Run("until it works", func(t *testing.T) {
		client, srv := newTestClient(t, outage, response{status: http.StatusBadGateway}, response{body: `{"webcams":[{"webcamCode":"a"}]}`})
		webcams, err := client.Webcams(t.Context())
		if err != nil || len(webcams) != 1 || len(srv.requests) != 3 {
			t.Errorf("got %d webcams, error %v after %d requests", len(webcams), err, len(srv.requests))
		}
	})

	t.Run("three times at most", func(t *testing.T) {
		client, srv := newTestClient(t, outage)
		_, err := client.WebcamsGeoJSON(t.Context(), GeoArea{})
		apiErr, ok := errors.AsType[*APIError](err)
		if !ok || apiErr.StatusCode != 522 || len(srv.requests) != 3 {
			t.Errorf("got error %v after %d requests", err, len(srv.requests))
		}
	})

	t.Run("on a transport error", func(t *testing.T) {
		var attempts atomic.Int64
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if attempts.Add(1) == 1 {
				conn, _, _ := w.(http.Hijacker).Hijack()
				conn.Close()
				return
			}
			w.Write([]byte(`{"images":[{"imageId":7}]}`))
		}))
		defer srv.Close()

		images, err := NewClient(WithBaseURL(srv.URL)).RecentImages(t.Context(), 1)
		if err != nil || len(images) != 1 || attempts.Load() != 2 {
			t.Errorf("got %d images, error %v after %d requests", len(images), err, attempts.Load())
		}
	})

	t.Run("not once the context is done", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		var attempts atomic.Int64
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts.Add(1)
			cancel()
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer srv.Close()

		if _, err := NewClient(WithBaseURL(srv.URL)).Webcams(ctx); err == nil || attempts.Load() != 1 {
			t.Errorf("got error %v after %d requests", err, attempts.Load())
		}
	})

	t.Run("not the writes", func(t *testing.T) {
		calls := map[string]func(*Client) error{
			"upload": func(c *Client) error {
				_, err := c.UploadImage(t.Context(), ImageUpload{Image: strings.NewReader("x")})
				return err
			},
			"housekeep": func(c *Client) error { _, err := c.Housekeep(t.Context()); return err },
			"purge":     func(c *Client) error { _, err := c.PurgeImages(t.Context(), 1); return err },
			"clear":     func(c *Client) error { _, err := c.AssignClearImage(t.Context(), "a", "1"); return err },
			"interest":  func(c *Client) error { _, err := c.SetInterest(t.Context(), "1", Interesting); return err },
			"webcam":    func(c *Client) error { _, err := c.CreateOrUpdateWebcam(t.Context(), WebcamInput{}); return err },
		}
		for name, call := range calls {
			client, srv := newTestClient(t, outage)
			if err := call(client); err == nil || len(srv.requests) != 1 {
				t.Errorf("%s: got error %v after %d requests", name, err, len(srv.requests))
			}
		}
	})
}

func TestHTTPClientOption(t *testing.T) {
	var used bool
	httpClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		used = true
		return http.DefaultTransport.RoundTrip(r)
	})}

	client, _ := newTestClient(t, response{body: "{}"})
	client = NewClient(WithBaseURL(client.baseURL), WithHTTPClient(httpClient))
	if _, err := client.Webcams(t.Context()); err != nil || !used {
		t.Errorf("custom HTTP client used: %t, error %v", used, err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDefaults(t *testing.T) {
	client := NewClient()
	if client.baseURL != DefaultBaseURL || client.httpClient != defaultHTTPClient {
		t.Errorf("got base URL %q and HTTP client %p", client.baseURL, client.httpClient)
	}
	if got := defaultHTTPClient.Transport.(*http.Transport).ResponseHeaderTimeout; got != 15*time.Second {
		t.Errorf("got a response header timeout of %s", got)
	}
}

// The error path only keeps the first KB of the body, so it has to drain the
// rest for the connection to be reused.
func TestResponsesReuseConnection(t *testing.T) {
	tests := map[string]struct {
		handler http.HandlerFunc
		wantErr bool
	}{
		"truncated error body": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, strings.Repeat("x", 5000), http.StatusInternalServerError)
			},
			wantErr: true,
		},
		// The real webcams payload is ~575 KB.
		"large json body": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				var body strings.Builder
				body.WriteString(`{"webcams":[`)
				for i := 0; body.Len() < 600<<10; i++ {
					if i > 0 {
						body.WriteString(",")
					}
					fmt.Fprintf(&body, `{"webcamCode":"code-%d","webcamName":"webcam %d"}`, i, i)
				}
				body.WriteString(`],"meta":{"webcamTotal":1}}`)
				w.Write([]byte(body.String()))
			},
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var connections atomic.Int64

			srv := httptest.NewUnstartedServer(test.handler)
			srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
				if state == http.StateNew {
					connections.Add(1)
				}
			}
			srv.Start()
			defer srv.Close()

			client := NewClient(WithBaseURL(srv.URL))
			for range 5 {
				_, err := client.Webcams(t.Context())
				if !test.wantErr {
					if err != nil {
						t.Fatal(err)
					}
					continue
				}

				apiErr, ok := errors.AsType[*APIError](err)
				if !ok || len(apiErr.Body) != 1024 {
					t.Fatalf("got error %v, want an *APIError with a 1024 bytes body", err)
				}
			}

			if got := connections.Load(); got != 1 {
				t.Errorf("got %d connections, want 1", got)
			}
		})
	}
}

func TestInvalidJSON(t *testing.T) {
	client, srv := newTestClient(t, response{body: "<html>maintenance</html>"})
	_, err := client.Webcams(t.Context())
	if err == nil || !strings.Contains(err.Error(), "unable to decode /webcamApi/webcams response") {
		t.Errorf("got error %v", err)
	}
	if len(srv.requests) != 1 {
		t.Errorf("got %d requests, want 1", len(srv.requests))
	}
}

func TestUploadImage(t *testing.T) {
	client, srv := newTestClient(t, response{body: `{"status":"ok"}`})

	res, err := client.UploadImage(t.Context(), ImageUpload{
		Image:      strings.NewReader("jpeg-data"),
		WebcamCode: "redoubt-2",
		Time:       time.Unix(1700000000, 0),
		Interest:   Interesting,
		NotNewest:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	equalJSON(t, `{"status":"ok"}`, string(res))

	req := srv.requests[0]
	if req.Method != http.MethodPost || req.URL.Path != "/imageApi/uploadImage" {
		t.Errorf("got %s %s", req.Method, req.URL.Path)
	}
	if contentType := req.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "multipart/form-data; boundary=") {
		t.Errorf("got content type %q", contentType)
	}
	for _, want := range []string{
		"name=\"webcamCode\"\r\n\r\nredoubt-2\r\n",
		"name=\"imageTimestamp\"\r\n\r\n1700000000\r\n",
		"name=\"interestingCode\"\r\n\r\nV\r\n",
		"name=\"notNewest\"\r\n\r\nY\r\n",
		"name=\"file\"; filename=\"image.jpg\"",
		"\r\n\r\njpeg-data\r\n",
	} {
		if !strings.Contains(srv.bodies[0], want) {
			t.Errorf("upload body misses %q:\n%s", want, srv.bodies[0])
		}
	}

	client.UploadImage(t.Context(), ImageUpload{Image: strings.NewReader("x"), FileName: "crater.png"})
	for _, want := range []string{
		`filename="crater.png"`,
		"name=\"interestingCode\"\r\n\r\nU\r\n",
		"name=\"notNewest\"\r\n\r\nN\r\n",
	} {
		if !strings.Contains(srv.bodies[1], want) {
			t.Errorf("upload body misses %q:\n%s", want, srv.bodies[1])
		}
	}
}

func TestCreateOrUpdateWebcam(t *testing.T) {
	client, srv := newTestClient(t, response{body: "{}"})

	_, err := client.CreateOrUpdateWebcam(t.Context(), WebcamInput{
		Code:      "TEST",
		Name:      "Test webcam label",
		Latitude:  90,
		Longitude: 160,
		Elevation: 900.5,
		Bearing:   45,
	})
	if err != nil {
		t.Fatal(err)
	}
	client.CreateOrUpdateWebcam(t.Context(), WebcamInput{Code: "FAA", FAA: true, VNum: "311320", VName: "Akutan", ExternalURL: "https://example.org"})

	req := srv.requests[0]
	if req.Method != http.MethodPost || req.URL.Path != "/webcamApi/webcam" || req.Header.Get("Content-Type") != "application/json" {
		t.Errorf("got %s %s as %s", req.Method, req.URL.Path, req.Header.Get("Content-Type"))
	}
	equalJSON(t, `{
		"webcamCode":"TEST","webcamName":"Test webcam label","latitude":"90","longitude":"160",
		"elevationM":"900.5","bearingDeg":"45","externalUrl":"","vnum":"","vName":"","faaInd":"N"
	}`, srv.bodies[0])
	equalJSON(t, `{
		"webcamCode":"FAA","webcamName":"","latitude":"0","longitude":"0","elevationM":"0","bearingDeg":"0",
		"externalUrl":"https://example.org","vnum":"311320","vName":"Akutan","faaInd":"Y"
	}`, srv.bodies[1])
}

func TestAssignVolcano(t *testing.T) {
	client, srv := newTestClient(t, response{body: "{}"})

	if _, err := client.AssignVolcano(t.Context(), "TEST", "311320", "Akutan"); err != nil {
		t.Fatal(err)
	}

	req := srv.requests[0]
	if req.Method != http.MethodPost || req.URL.Path != "/webcamApi/assignVolcano" {
		t.Errorf("got %s %s", req.Method, req.URL.Path)
	}
	equalJSON(t, `{"webcamCode":"TEST","vnum":"311320","vName":"Akutan"}`, srv.bodies[0])
}

func TestWebcamsGeoJSON(t *testing.T) {
	const payload = `{"type":"FeatureCollection","features":[]}`
	client, _ := newTestClient(t, response{body: payload})

	got, err := client.WebcamsGeoJSON(t.Context(), GeoArea{})
	if err != nil || string(got) != payload {
		t.Errorf("got %s, error %v", got, err)
	}
}

func TestDecodeWebcams(t *testing.T) {
	// The second webcam is what the API sends for one without volcano, images
	// or coordinates: nulls, an empty array, and today as its image dates.
	const payload = `{"webcams":[{
		"webcamCode":"akunIsland-N","webcamName":"Akun Island - N","latitude":54.146948,"longitude":-165.60517,
		"elevationM":20.1168,"bearingDeg":350,"externalUrl":"http://example.org/akun","faaInd":"Y",
		"vnum":"311320","vName":"Akutan","hasImages":"Y","imageTotal":7,
		"firstImageDate":"Tue, 12 Mar 2024 22:21:54 +0000","firstImageTimestamp":1710282114,
		"lastImageDate":"Mon, 31 Mar 2025 05:51:26 +0000","lastImageTimestamp":1743400286,
		"clearImageUrl":"https://example.org/clear.jpg","currentImageUrl":"https://example.org/current.jpg",
		"currentMediumImageUrl":"https://example.org/medium.jpg","currentThumbImageUrl":"https://example.org/thumb.jpg",
		"newestImage":{"newestForWebcam":"Y","imageId":36974963,"md5":"202aa82b","imageTimestamp":1743400286,
			"imageDate":"Mon, 31 Mar 2025 05:51:26 +0000","isNighttimeInd":"N","imageUrl":"https://example.org/i.jpg",
			"interestingCode":"N"},
		"timezone":"America/Anchorage",
		"suninfo":{"timezone":"UTC","civil_twilight_sunrise":"Sun, 27 Dec 2026 18:38:20 +0000",
			"civil_twilight_sunset":"Mon, 28 Dec 2026 03:29:01 +0000","time_in":"Sun, 27 Dec 2026 21:46:24 +0000",
			"civil_twilight_sunrise_unixtime":1798396700,"civil_twilight_sunset_unixtime":1798428541,
			"time_in_unixtime":1798407984}
	},{
		"webcamCode":"empty","webcamName":"Empty","latitude":0,"longitude":0,"elevationM":0,"bearingDeg":0,
		"externalUrl":null,"faaInd":"N","vnum":null,"vName":null,"hasImages":"N","imageTotal":0,
		"firstImageDate":"Sun, 27 Dec 2026 21:46:24 +0000","firstImageTimestamp":0,
		"lastImageDate":"Sun, 27 Dec 2026 21:46:24 +0000","lastImageTimestamp":0,
		"clearImageUrl":"","currentImageUrl":null,"currentMediumImageUrl":null,"currentThumbImageUrl":null,
		"newestImage":[],"timezone":"UTC","suninfo":null
	}],"meta":{"webcamTotal":2,"apiUrl":"https://example.org/api","querySec":1}}`

	client, _ := newTestClient(t, response{body: payload})
	webcams, err := client.Webcams(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := []Webcam{{
		Code:        "akunIsland-N",
		Name:        "Akun Island - N",
		ExternalURL: "http://example.org/akun",
		Timezone:    "America/Anchorage",
		Latitude:    54.146948,
		Longitude:   -165.60517,
		Elevation:   20.1168,
		Bearing:     350,
		FAA:         true,
		VNum:        "311320",
		VName:       "Akutan",
		HasImages:   true,
		ImageTotal:  7,
		FirstImage:  time.Date(2024, 3, 12, 22, 21, 54, 0, time.UTC),
		LastImage:   time.Date(2025, 3, 31, 5, 51, 26, 0, time.UTC),
		NewestImage: Image{
			ID:        36974963,
			MD5:       "202aa82b",
			URL:       "https://example.org/i.jpg",
			Time:      time.Date(2025, 3, 31, 5, 51, 26, 0, time.UTC),
			Newest:    true,
			TimeOfDay: Day,
			Interest:  Uninteresting,
		},
		ClearImageURL:         "https://example.org/clear.jpg",
		CurrentImageURL:       "https://example.org/current.jpg",
		CurrentMediumImageURL: "https://example.org/medium.jpg",
		CurrentThumbImageURL:  "https://example.org/thumb.jpg",
		Sun: Sun{
			Timezone: "UTC",
			Time:     time.Date(2026, 12, 27, 21, 46, 24, 0, time.UTC),
			Sunrise:  time.Date(2026, 12, 27, 18, 38, 20, 0, time.UTC),
			Sunset:   time.Date(2026, 12, 28, 3, 29, 1, 0, time.UTC),
		},
	}, {
		Code:     "empty",
		Name:     "Empty",
		Timezone: "UTC",
	}}
	if !reflect.DeepEqual(webcams, want) {
		t.Errorf("got  %+v\nwant %+v", webcams, want)
	}
	if loc := webcams[0].FirstImage.Location(); loc != time.UTC {
		t.Errorf("got dates in %s, want UTC", loc)
	}
}

func TestDecodeWebcam(t *testing.T) {
	client, _ := newTestClient(t, response{body: `{"webcam":{"webcamCode":"akunIsland-N","bearingDeg":12.5},"meta":{}}`})
	webcam, err := client.Webcam(t.Context(), "akunIsland-N")
	if err != nil || webcam.Code != "akunIsland-N" || webcam.Bearing != 12.5 {
		t.Errorf("got %+v, error %v", webcam, err)
	}
}

func TestDecodeImages(t *testing.T) {
	// The API omits or nulls out what it has nothing to report for.
	const payload = `{
		"images":[{
			"imageId":48002367,"md5":"74ab8e96","webcamCode":"kilauea-kw-cam","newestForWebcam":"Y",
			"imageTimestamp":1787055121,"imageDate":"Tue, 18 Aug 2026 12:12:01 +0000",
			"isNighttimeInd":"Y","interestingCode":"V","imageUrl":"https://example.org/i.jpg",
			"suninfo":{"timezone":"UTC","time_in_unixtime":1787055121,"time_in":"Tue, 18 Aug 2026 12:12:01 +0000",
				"civil_twilight_sunrise":"Tue, 18 Aug 2026 15:40:08 +0000","civil_twilight_sunrise_unixtime":1787067608,
				"civil_twilight_sunset":"Wed, 19 Aug 2026 05:09:41 +0000","civil_twilight_sunset_unixtime":1787116181}
		},{
			"imageId":48002365,"newestForWebcam":"N","isNighttimeInd":"?","interestingCode":"U","suninfo":null
		},{
			"imageId":48002364,"imageTimestamp":null,"isNighttimeInd":"N","interestingCode":"N"
		},null],
		"meta":{"imageTotal":4,"firstImageTimestamp":null,"lastImageTimestamp":null,
			"apiUrl":"https://example.org/api","querySec":11}
	}`

	want := []Image{{
		ID:         48002367,
		MD5:        "74ab8e96",
		WebcamCode: "kilauea-kw-cam",
		URL:        "https://example.org/i.jpg",
		Time:       time.Date(2026, 8, 18, 12, 12, 1, 0, time.UTC),
		Newest:     true,
		TimeOfDay:  Night,
		Interest:   Interesting,
		Sun: Sun{
			Timezone: "UTC",
			Time:     time.Date(2026, 8, 18, 12, 12, 1, 0, time.UTC),
			Sunrise:  time.Date(2026, 8, 18, 15, 40, 8, 0, time.UTC),
			Sunset:   time.Date(2026, 8, 19, 5, 9, 41, 0, time.UTC),
		},
	}, {
		ID: 48002365,
	}, {
		ID:        48002364,
		TimeOfDay: Day,
		Interest:  Uninteresting,
	}, {}}

	calls := map[string]func(*Client) ([]Image, error){
		"images":        func(c *Client) ([]Image, error) { return c.Images(t.Context(), "kilauea-kw-cam", ImageQuery{}) },
		"recent":        func(c *Client) ([]Image, error) { return c.RecentImages(t.Context(), 4) },
		"interesting":   func(c *Client) ([]Image, error) { return c.InterestingImages(t.Context(), 1) },
		"uninteresting": func(c *Client) ([]Image, error) { return c.UninterestingImages(t.Context(), 1) },
	}
	for name, call := range calls {
		client, _ := newTestClient(t, response{body: payload})
		images, err := call(client)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(images, want) {
			t.Errorf("%s: got  %+v\nwant %+v", name, images, want)
		}
	}
}

func TestDecodeErrors(t *testing.T) {
	for _, payload := range []string{
		`{"webcams":[{"webcamCode":12}]}`,
		`{"webcams":[{"newestImage":{"imageId":"x"}}]}`,
		`{"webcams":[{"suninfo":{"timezone":3}}]}`,
	} {
		client, _ := newTestClient(t, response{body: payload})
		if _, err := client.Webcams(t.Context()); err == nil {
			t.Errorf("no error decoding %s", payload)
		}
	}
}

func TestStrings(t *testing.T) {
	for value, want := range map[fmt.Stringer]string{
		Day: "day", Night: "night", UnknownTimeOfDay: "unknown",
		Interesting: "interesting", Uninteresting: "uninteresting", UnknownInterest: "unknown",
	} {
		if got := value.String(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestDownload(t *testing.T) {
	client, srv := newTestClient(t, response{status: 522}, response{body: "jpeg-data"})

	data, err := client.Download(t.Context(), client.baseURL+"/images/webcams//a/1.jpg")
	if err != nil || string(data) != "jpeg-data" || len(srv.requests) != 2 {
		t.Fatalf("got %q, error %v after %d requests", data, err, len(srv.requests))
	}
	req := srv.requests[1]
	if req.Method != http.MethodGet || req.URL.Path != "/images/webcams//a/1.jpg" || req.Header.Get("username") != "user" {
		t.Errorf("got %s %s as %q", req.Method, req.URL.Path, req.Header.Get("username"))
	}

	// Credentials stay with the API, even for a host that only starts like it.
	var header http.Header
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { header = r.Header }))
	defer other.Close()
	elsewhere := NewClient(WithBaseURL(other.URL[:len(other.URL)-1]), WithCredentials("user", "pass"))
	if _, err := elsewhere.Download(t.Context(), other.URL+"/1.jpg"); err != nil {
		t.Fatal(err)
	}
	if header.Get("username") != "" || header.Get("password") != "" {
		t.Errorf("credentials sent to another host: %v", header)
	}

	client, _ = newTestClient(t, response{status: http.StatusNotFound})
	if _, err := client.Download(t.Context(), client.baseURL+"/missing.jpg"); !errors.Is(err, ErrNotFound) {
		t.Errorf("got error %v, want ErrNotFound", err)
	}
}

// archive is a fake API serving the images of one webcam, taken at times.
type archive struct {
	times []int64
	// first is the webcam's firstImageTimestamp, 0 for one without images.
	first int64
	// on runs before the nth image request is answered, and can make it fail.
	on func(a *archive, n int) (fail bool)

	ranges [][2]int64
	paths  []string
}

func (a *archive) client(t *testing.T) *Client {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.paths = append(a.paths, r.URL.Path)
		if r.URL.Path == "/webcamApi/webcam/cam" {
			fmt.Fprintf(w, `{"webcam":{"webcamCode":"cam","firstImageTimestamp":%d}}`, a.first)
			return
		}

		var from, to int64
		var order string
		var limit int
		if _, err := fmt.Sscanf(strings.ReplaceAll(r.URL.Path, "/", " "), " imageApi webcam cam %d %d %s %d", &from, &to, &order, &limit); err != nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		a.ranges = append(a.ranges, [2]int64{from, to})
		if a.on != nil && a.on(a, len(a.ranges)) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		var matched []int64
		for _, ts := range a.times {
			if ts >= from && ts <= to {
				matched = append(matched, ts)
			}
		}
		slices.Sort(matched)
		if order == "newestFirst" {
			slices.Reverse(matched)
		}
		if limit > 0 {
			matched = matched[:min(limit, len(matched))]
		}

		var body strings.Builder
		body.WriteString(`{"images":[`)
		for i, ts := range matched {
			if i > 0 {
				body.WriteString(",")
			}
			fmt.Fprintf(&body, `{"imageId":%d,"imageTimestamp":%d}`, ts, ts)
		}
		body.WriteString("]}")
		w.Write([]byte(body.String()))
	}))
	t.Cleanup(srv.Close)

	return NewClient(WithBaseURL(srv.URL))
}

func collect(t *testing.T, seq func(func(Image, error) bool)) []int64 {
	t.Helper()

	var times []int64
	for image, err := range seq {
		if err != nil {
			t.Fatal(err)
		}
		times = append(times, image.Time.Unix())
	}
	return times
}

func TestImagesSeq(t *testing.T) {
	const day = 24 * 60 * 60
	const lo, hi = 1_000_000, 1_000_000 + 10*day

	// Images on every bound a stretch can have, and on both ends of the range.
	times := []int64{lo - 1, lo, lo + 1, lo + day - 1, lo + day, lo + 3*day - 1, lo + 3*day, lo + 5*day, hi - 3*day, hi - 3*day + 1, hi - day, hi - day + 1, hi - 1, hi, hi + 1}
	inRange := times[1 : len(times)-1]
	query := ImageQuery{Since: time.Unix(lo, 0), Until: time.Unix(hi, 0)}

	t.Run("newest first", func(t *testing.T) {
		a := &archive{times: times}
		got := collect(t, a.client(t).ImagesSeq(t.Context(), "cam", query))

		want := slices.Clone(inRange)
		slices.Reverse(want)
		if !slices.Equal(got, want) {
			t.Errorf("got  %v\nwant %v", got, want)
		}
		// Each stretch is twice the one before as long as they are quiet.
		wantRanges := [][2]int64{{hi - day + 1, hi}, {hi - 3*day + 1, hi - day}, {hi - 7*day + 1, hi - 3*day}, {lo, hi - 7*day}}
		if !slices.Equal(a.ranges, wantRanges) {
			t.Errorf("got ranges  %v\nwant ranges %v", a.ranges, wantRanges)
		}
		if slices.Contains(a.paths, "/webcamApi/webcam/cam") {
			t.Error("the webcam was fetched although the query has a Since")
		}
	})

	t.Run("oldest first", func(t *testing.T) {
		a := &archive{times: times}
		query := query
		query.OldestFirst = true
		got := collect(t, a.client(t).ImagesSeq(t.Context(), "cam", query))

		if !slices.Equal(got, inRange) {
			t.Errorf("got  %v\nwant %v", got, inRange)
		}
		wantRanges := [][2]int64{{lo, lo + day - 1}, {lo + day, lo + 3*day - 1}, {lo + 3*day, lo + 7*day - 1}, {lo + 7*day, hi}}
		if !slices.Equal(a.ranges, wantRanges) {
			t.Errorf("got ranges  %v\nwant ranges %v", a.ranges, wantRanges)
		}
		if !strings.HasSuffix(a.paths[0], "/oldestFirst/0") {
			t.Errorf("got path %s", a.paths[0])
		}
	})

	t.Run("limit", func(t *testing.T) {
		for limit, wantRequests := range map[int]int{1: 1, 3: 1, 4: 2, 5: 2, 6: 3} {
			a := &archive{times: times}
			query := query
			query.Limit = limit
			got := collect(t, a.client(t).ImagesSeq(t.Context(), "cam", query))
			if len(got) != limit || got[0] != hi || len(a.ranges) != wantRequests {
				t.Errorf("limit %d: got %v in %d requests, want %d", limit, got, len(a.ranges), wantRequests)
			}
		}
	})

	t.Run("stopped", func(t *testing.T) {
		a := &archive{times: times}
		for range a.client(t).ImagesSeq(t.Context(), "cam", query) {
			break
		}
		if len(a.ranges) != 1 {
			t.Errorf("got %d requests after stopping at the first image, want 1", len(a.ranges))
		}
	})

	t.Run("from the first image", func(t *testing.T) {
		a := &archive{times: times, first: lo - 1}
		got := collect(t, a.client(t).ImagesSeq(t.Context(), "cam", ImageQuery{Until: time.Unix(lo+day, 0), OldestFirst: true}))

		if !slices.Equal(got, times[:5]) {
			t.Errorf("got %v, want %v", got, times[:5])
		}
		if want := [][2]int64{{lo - 1, lo + day - 2}, {lo + day - 1, lo + day}}; !slices.Equal(a.ranges, want) {
			t.Errorf("got ranges %v, want %v", a.ranges, want)
		}
	})

	t.Run("until now", func(t *testing.T) {
		now := time.Now().Unix()
		a := &archive{times: []int64{now - 30, now + 3600}}
		got := collect(t, a.client(t).ImagesSeq(t.Context(), "cam", ImageQuery{Since: time.Unix(now-60, 0)}))
		if !slices.Equal(got, []int64{now - 30}) || a.ranges[0][0] != now-60 || a.ranges[0][1] < now || a.ranges[0][1] > now+5 {
			t.Errorf("got %v from %v", got, a.ranges)
		}
	})

	t.Run("webcam without images", func(t *testing.T) {
		a := &archive{}
		got := collect(t, a.client(t).ImagesSeq(t.Context(), "cam", ImageQuery{Until: time.Unix(hi, 0)}))
		if len(got) != 0 || !slices.Equal(a.ranges, [][2]int64{{0, hi}}) {
			t.Errorf("got %v from %v, want nothing from a single request", got, a.ranges)
		}
	})

	t.Run("empty range", func(t *testing.T) {
		a := &archive{times: times}
		got := collect(t, a.client(t).ImagesSeq(t.Context(), "cam", ImageQuery{Since: time.Unix(hi, 0), Until: time.Unix(lo, 0)}))
		if len(got) != 0 || len(a.ranges) != 0 {
			t.Errorf("got %v from %v", got, a.ranges)
		}

		got = collect(t, a.client(t).ImagesSeq(t.Context(), "cam", ImageQuery{Since: time.Unix(hi, 0), Until: time.Unix(hi, 0)}))
		if !slices.Equal(got, []int64{hi}) {
			t.Errorf("got %v for a range of one second, want %d", got, hi)
		}
	})

	t.Run("busy and quiet stretches", func(t *testing.T) {
		a := &archive{}
		// 5001 images in the first day, 500 in the half day after it.
		for i := range int64(5001) {
			a.times = append(a.times, lo+i)
		}
		for i := range int64(500) {
			a.times = append(a.times, lo+day+i)
		}
		query := query
		query.OldestFirst = true
		got := collect(t, a.client(t).ImagesSeq(t.Context(), "cam", query))

		if !slices.Equal(got, a.times) {
			t.Errorf("got %d images, want the %d of the archive in order", len(got), len(a.times))
		}
		// Halved after the busy day, kept after 500 images, doubled after none.
		want := [][2]int64{{lo, lo + day - 1}, {lo + day, lo + day + day/2 - 1}, {lo + day + day/2, lo + 2*day - 1}, {lo + 2*day, lo + 3*day - 1}, {lo + 3*day, lo + 5*day - 1}, {lo + 5*day, lo + 9*day - 1}, {lo + 9*day, hi}}
		if !slices.Equal(a.ranges, want) {
			t.Errorf("got ranges  %v\nwant ranges %v", a.ranges, want)
		}
	})

	t.Run("errors", func(t *testing.T) {
		for from, wantImages := range map[int]int{1: 0, 2: 3} {
			a := &archive{times: times, on: func(_ *archive, n int) bool { return n >= from }}

			var images, failures int
			var last error
			for _, err := range a.client(t).ImagesSeq(t.Context(), "cam", query) {
				if last = err; err != nil {
					failures++
					continue
				}
				images++
			}
			if !errors.Is(last, ErrRejected) || failures != 1 || images != wantImages || len(a.ranges) != from {
				t.Errorf("failing from request %d: got %d images and %d failures in %d requests, the last error %v", from, images, failures, len(a.ranges), last)
			}
		}

		a := &archive{}
		client := a.client(t)
		client.baseURL += "/nowhere"
		var errs []error
		for image, err := range client.ImagesSeq(t.Context(), "cam", ImageQuery{}) {
			if errs = append(errs, err); err == nil {
				t.Errorf("got image %+v from an API that fails", image)
			}
		}
		if len(errs) != 1 || !errors.Is(errs[0], ErrNotFound) || len(a.paths) != 1 {
			t.Errorf("got errors %v after %d requests, want ErrNotFound after 1", errs, len(a.paths))
		}
	})
}

func TestWatch(t *testing.T) {
	const newest = 1_000_000
	publish := func(at map[int][]int64) func(*archive, int) bool {
		return func(a *archive, n int) bool {
			a.times = append(a.times, at[n]...)
			return false
		}
	}

	t.Run("new images", func(t *testing.T) {
		a := &archive{
			times: []int64{newest - 60, newest},
			on:    publish(map[int][]int64{2: {newest + 30, newest + 20}, 4: {newest + 40}}),
		}

		var got []int64
		for image, err := range a.client(t).Watch(t.Context(), "cam", time.Millisecond) {
			if err != nil {
				t.Fatal(err)
			}
			if got = append(got, image.Time.Unix()); len(got) == 3 {
				break
			}
		}

		if want := []int64{newest + 20, newest + 30, newest + 40}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
		if len(a.ranges) != 4 || !strings.HasSuffix(a.paths[0], "/newestFirst/1") || !strings.HasSuffix(a.paths[1], "/oldestFirst/0") {
			t.Fatalf("got requests %v", a.paths)
		}
		// Each check starts right after the last image seen.
		if a.ranges[0][0] != 0 || a.ranges[1][0] != newest+1 || a.ranges[2][0] != newest+31 || a.ranges[3][0] != newest+31 {
			t.Errorf("got ranges %v", a.ranges)
		}
	})

	t.Run("webcam without images", func(t *testing.T) {
		start := time.Now().Unix()
		a := &archive{on: func(a *archive, n int) bool {
			if n > 1 {
				a.times = []int64{start - 1, time.Now().Unix()}
			}
			return false
		}}

		for image, err := range a.client(t).Watch(t.Context(), "cam", time.Millisecond) {
			if err != nil || image.Time.Unix() < start {
				t.Errorf("got image of %s, error %v", image.Time, err)
			}
			break
		}
		if since := a.ranges[1][0]; since < start || since > start+5 {
			t.Errorf("watching from %d, want from now, %d", since, start)
		}
	})

	t.Run("a failed check doesn't end it", func(t *testing.T) {
		a := &archive{times: []int64{newest}}
		a.on = func(a *archive, n int) bool {
			a.times = append(a.times, map[int][]int64{2: {newest + 20}, 4: {newest + 30}}[n]...)
			return n == 3
		}

		var got []string
		for image, err := range a.client(t).Watch(t.Context(), "cam", time.Millisecond) {
			if err != nil {
				got = append(got, fmt.Sprint(errors.Is(err, ErrRejected), image.ID))
				continue
			}
			if got = append(got, fmt.Sprint(image.ID)); len(got) == 3 {
				break
			}
		}
		if want := []string{fmt.Sprint(newest + 20), "true 0", fmt.Sprint(newest + 30)}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
		if a.ranges[3][0] != newest+21 {
			t.Errorf("got ranges %v", a.ranges)
		}
	})

	t.Run("stopped on a failed check", func(t *testing.T) {
		a := &archive{times: []int64{newest}, on: func(_ *archive, n int) bool { return n >= 2 }}
		for range a.client(t).Watch(t.Context(), "cam", time.Millisecond) {
			break
		}
		if len(a.ranges) != 2 {
			t.Errorf("got %d requests, want 2", len(a.ranges))
		}
	})

	t.Run("a failed first check ends it", func(t *testing.T) {
		a := &archive{on: func(*archive, int) bool { return true }}
		var errs []error
		for _, err := range a.client(t).Watch(t.Context(), "cam", time.Millisecond) {
			errs = append(errs, err)
		}
		if len(errs) != 1 || !errors.Is(errs[0], ErrRejected) || len(a.ranges) != 1 {
			t.Errorf("got errors %v after %d requests", errs, len(a.ranges))
		}
	})

	t.Run("until the context is done", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		a := &archive{times: []int64{newest}, on: publish(map[int][]int64{2: {newest + 20}})}
		images := 0
		for _, err := range a.client(t).Watch(ctx, "cam", time.Millisecond) {
			if err != nil {
				t.Error(err)
			}
			images++
			cancel()
		}
		if images != 1 {
			t.Errorf("got %d images, want 1", images)
		}

		// Done in the middle of a check, there is nothing to report.
		ctx, cancel = context.WithCancel(t.Context())
		a = &archive{times: []int64{newest}, on: func(_ *archive, n int) bool {
			if n == 2 {
				cancel()
			}
			return n == 2
		}}
		for image, err := range a.client(t).Watch(ctx, "cam", time.Millisecond) {
			t.Errorf("got image %+v, error %v", image, err)
		}
		if len(a.ranges) != 2 {
			t.Errorf("got %d requests, want 2", len(a.ranges))
		}
	})

	t.Run("at the given interval", func(t *testing.T) {
		a := &archive{times: []int64{newest}, on: publish(map[int][]int64{3: {newest + 20}})}
		start := time.Now()
		for range a.client(t).Watch(t.Context(), "cam", 40*time.Millisecond) {
			break
		}
		if elapsed := time.Since(start); elapsed < 80*time.Millisecond || elapsed > 2*time.Second {
			t.Errorf("two checks took %s, want about 80ms", elapsed)
		}
	})
}

func TestDistance(t *testing.T) {
	tests := []struct {
		lat1, long1, lat2, long2, want float64
	}{
		{0, 0, 0, 0, 0},
		{0, 0, 0, 1, 111.19492664455873},
		{19.4, -155.3, 19.5, -155.3, 11.11949266445603},
		{48.8566, 2.3522, 51.5074, -0.1278, 343.55606034104164},
		{-33.8688, 151.2093, 35.6762, 139.6503, 7825.818616516158},
	}
	for _, test := range tests {
		for _, got := range []float64{
			Webcam{Latitude: test.lat1, Longitude: test.long1}.DistanceTo(test.lat2, test.long2),
			Webcam{Latitude: test.lat2, Longitude: test.long2}.DistanceTo(test.lat1, test.long1),
		} {
			if math.Abs(got-test.want) > 1e-6 {
				t.Errorf("got %f km between %v,%v and %v,%v, want %f", got, test.lat1, test.long1, test.lat2, test.long2, test.want)
			}
		}
	}
}

func TestNear(t *testing.T) {
	codes := func(webcams []Webcam) []string {
		var codes []string
		for _, w := range webcams {
			codes = append(codes, w.Code)
		}
		return codes
	}

	webcams := []Webcam{
		{Code: "far", Latitude: 20.4, Longitude: -155.3},
		{Code: "close", Latitude: 19.5, Longitude: -155.3},
		{Code: "nowhere"},
		{Code: "there", Latitude: 19.4, Longitude: -155.3},
		{Code: "close too", Latitude: 19.25, Longitude: -155.3},
		{Code: "equator", Longitude: -155.3},
		{Code: "greenwich", Latitude: 19.4},
	}

	if got, want := codes(Near(webcams, 19.4, -155.3, 50)), []string{"there", "close", "close too"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := Near(webcams, 19.4, -155.3, 50); got[1].Latitude != 19.5 {
		t.Errorf("got %+v, want the whole webcam", got[1])
	}
	// The radius is inclusive.
	edge := webcams[0].DistanceTo(19.4, -155.3)
	if got, want := codes(Near(webcams, 19.4, -155.3, edge)), []string{"there", "close", "close too", "far"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// Only 0,0 stands for no coordinates.
	if got, want := codes(Near(webcams, 0.01, -155.3, 5)), []string{"equator"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got, want := codes(Near(webcams, 19.4, 0.01, 5)), []string{"greenwich"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := Near(webcams, 0, 0, 1); len(got) != 0 {
		t.Errorf("got %v at 0,0, want nothing", codes(got))
	}
}

func TestVolcanoes(t *testing.T) {
	webcams := []Webcam{
		{Code: "b1", VNum: "2", VName: "Mt. B"},
		{Code: "none", VName: "ignored"},
		{Code: "z1", VNum: "1", VName: "Zeta"},
		{Code: "b2", VNum: "2", VName: "Mount B"},
		{Code: "b3", VNum: "2", VName: "Mount B"},
		{Code: "a1", VNum: "3", VName: "Alpha"},
		{Code: "z2", VNum: "1", VName: "Zeta volcano"},
	}

	want := []Volcano{
		{VNum: "3", Name: "Alpha", Webcams: []Webcam{webcams[5]}},
		{VNum: "2", Name: "Mount B", Webcams: []Webcam{webcams[0], webcams[3], webcams[4]}},
		{VNum: "1", Name: "Zeta", Webcams: []Webcam{webcams[2], webcams[6]}},
	}
	if got := Volcanoes(webcams); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if got := Volcanoes(nil); len(got) != 0 {
		t.Errorf("got %+v from no webcam", got)
	}
}

func TestSunTimeOfDay(t *testing.T) {
	const day = 24 * 60 * 60
	sunrise, sunset := time.Unix(100_000, 0), time.Unix(140_000, 0)
	for at, want := range map[int64]TimeOfDay{
		99_999: Night, 100_000: Day, 120_000: Day, 139_999: Day, 140_000: Night, 150_000: Night,
		// The sunrise and sunset of another day stand for those of every day.
		120_000 - day: Day, 120_000 + 3*day: Day, 99_999 - day: Night, 140_000 + day: Night, 100_000 - 2*day: Day,
	} {
		if got := (Sun{Time: time.Unix(at, 0), Sunrise: sunrise, Sunset: sunset}).TimeOfDay(); got != want {
			t.Errorf("at %d: got %s, want %s", at, got, want)
		}
	}
	// A sunset given before its sunrise is the one of the day before.
	if got := (Sun{Time: time.Unix(120_000, 0), Sunrise: sunrise, Sunset: sunset.Add(-24 * time.Hour)}).TimeOfDay(); got != Day {
		t.Errorf("got %s with the sunset of the day before, want day", got)
	}
	if got := (Sun{Time: time.Unix(150_000, 0), Sunrise: sunrise, Sunset: sunset.Add(-24 * time.Hour)}).TimeOfDay(); got != Night {
		t.Errorf("got %s with the sunset of the day before, want night", got)
	}
	for _, sun := range []Sun{{}, {Sunrise: sunrise, Sunset: sunset}, {Time: sunrise, Sunset: sunset}, {Time: sunrise, Sunrise: sunrise}} {
		if got := sun.TimeOfDay(); got != UnknownTimeOfDay {
			t.Errorf("got %s for %+v, want unknown", got, sun)
		}
	}
}

// The API flags an image as night when it is before the sunrise of its UTC
// date, which is the afternoon in Hawaii.
func TestDecodeImageTimeOfDay(t *testing.T) {
	const payload = `{"images":[{
		"imageId":1,"imageTimestamp":1798416123,"isNighttimeInd":"Y",
		"suninfo":{"time_in_unixtime":1798416123,"civil_twilight_sunrise_unixtime":1798475396,"civil_twilight_sunset_unixtime":1798517749}
	},{
		"imageId":2,"imageTimestamp":1798440000,"isNighttimeInd":"N",
		"suninfo":{"time_in_unixtime":1798440000,"civil_twilight_sunrise_unixtime":1798475396,"civil_twilight_sunset_unixtime":1798517749}
	},{
		"imageId":3,"imageTimestamp":1798416123,"isNighttimeInd":"Y","suninfo":{"time_in_unixtime":1798416123}
	}]}`
	client, _ := newTestClient(t, response{body: payload})
	images, err := client.RecentImages(t.Context(), 3)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []TimeOfDay{Day, Night, Night} {
		if images[i].TimeOfDay != want {
			t.Errorf("image %d: got %s, want %s", images[i].ID, images[i].TimeOfDay, want)
		}
	}
}

func TestLive(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping test hitting the live API")
	}

	client := NewClient()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()

	webcam, err := client.Webcam(ctx, "akunIsland-N")
	if err != nil || webcam.Code != "akunIsland-N" || webcam.VNum != "311320" || webcam.Latitude == 0 {
		t.Fatalf("got webcam %+v, error %v", webcam, err)
	}

	if _, err := client.Webcam(ctx, "not-a-webcam"); !errors.Is(err, ErrRejected) {
		t.Errorf("got error %v for an unknown webcam, want ErrRejected", err)
	}

	webcams, err := client.Webcams(ctx)
	if err != nil || len(webcams) < 400 {
		t.Fatalf("got %d webcams, error %v", len(webcams), err)
	}
	for _, w := range webcams {
		if w.HasImages != (w.NewestImage.ID != 0) || w.HasImages != (w.ImageTotal > 0) {
			t.Errorf("webcam %s: has images %t, newest %d, total %d", w.Code, w.HasImages, w.NewestImage.ID, w.ImageTotal)
		}
		if !w.HasImages && !w.LastImage.IsZero() {
			t.Errorf("webcam %s: has no image but a last image date of %s", w.Code, w.LastImage)
		}
	}

	images, err := client.Images(ctx, "kilauea-kw-cam", ImageQuery{Since: time.Now().Add(-6 * time.Hour), Limit: 3})
	if err != nil || len(images) != 3 || !images[0].Time.After(images[2].Time) {
		t.Fatalf("got images %+v, error %v", images, err)
	}

	oldest, err := client.Images(ctx, "kilauea-kw-cam", ImageQuery{Since: time.Now().Add(-6 * time.Hour), Limit: 3, OldestFirst: true})
	if err != nil || len(oldest) != 3 || !oldest[0].Time.Before(oldest[2].Time) || !oldest[2].Time.Before(images[2].Time) {
		t.Fatalf("got oldest images %+v, error %v", oldest, err)
	}

	if _, err := client.Images(ctx, "not-a-webcam", ImageQuery{Limit: 1}); !errors.Is(err, ErrRejected) {
		t.Errorf("got error %v for the images of an unknown webcam, want ErrRejected", err)
	}

	recent, err := client.RecentImages(ctx, 2)
	if err != nil || len(recent) != 2 || recent[0].URL == "" || recent[0].WebcamCode == "" {
		t.Fatalf("got recent images %+v, error %v", recent, err)
	}

	jpeg, err := client.Download(ctx, images[0].URL)
	if err != nil || !strings.HasPrefix(string(jpeg), "\xff\xd8") {
		t.Errorf("got %d bytes starting with %.4q, error %v", len(jpeg), jpeg, err)
	}

	// All of a webcam's images, a few of them over years.
	var all []Image
	for image, err := range client.ImagesSeq(ctx, "akunIsland-N", ImageQuery{OldestFirst: true}) {
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, image)
	}
	if len(all) != webcam.ImageTotal || !all[0].Time.Equal(webcam.FirstImage) || !all[len(all)-1].Time.Equal(webcam.LastImage) {
		t.Errorf("got %d images from %s to %s, want %d from %s to %s", len(all), all[0].Time, all[len(all)-1].Time, webcam.ImageTotal, webcam.FirstImage, webcam.LastImage)
	}

	latest, err := client.Images(ctx, "kilauea-kw-cam", ImageQuery{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	var streamed []Image
	for image, err := range client.ImagesSeq(ctx, "kilauea-kw-cam", ImageQuery{Until: latest[0].Time, Limit: 5}) {
		if err != nil {
			t.Fatal(err)
		}
		streamed = append(streamed, image)
	}
	if !reflect.DeepEqual(streamed, latest) {
		t.Errorf("got streamed images %+v, want %+v", streamed, latest)
	}

	if near := Near(webcams, 19.421, -155.287, 30); len(near) == 0 || near[0].VName != "Kilauea" {
		t.Errorf("got webcams %+v near Kilauea", near)
	}
	if volcanoes := Volcanoes(webcams); len(volcanoes) < 30 || !slices.ContainsFunc(volcanoes, func(v Volcano) bool { return v.Name == "Kilauea" && len(v.Webcams) > 5 }) {
		t.Errorf("got %d volcanoes, or Kilauea is not one of them", len(volcanoes))
	}

	geojson, err := client.WebcamsGeoJSON(ctx, GeoArea{Lat1: 60, Lat2: 70, Long1: -150, Long2: -160})
	if err != nil || !json.Valid(geojson) || !strings.Contains(string(geojson), `"FeatureCollection"`) {
		t.Fatalf("got GeoJSON %.100s, error %v", geojson, err)
	}

	if _, err := client.InterestingImages(ctx, 30); err != nil {
		t.Error(err)
	}
	if _, err := client.UninterestingImages(ctx, 1); err != nil {
		t.Error(err)
	}

	// Every write endpoint needs credentials we don't have here.
	if err := client.AuthCheck(ctx); !errors.Is(err, ErrNotAuthorized) {
		t.Errorf("got error %v, want ErrNotAuthorized", err)
	}

	// The AVO instance serves the catalog from its own database.
	if avo, err := NewClient(WithBaseURL(AVOBaseURL)).Webcams(ctx); err != nil || len(avo) < 400 {
		t.Errorf("got %d webcams from AVO, error %v", len(avo), err)
	}
}
