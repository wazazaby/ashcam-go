package ashcam

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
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
