package ashcam

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"
)

// Webcam is one webcam and its current state. The catalog is the same on both
// instances, the images it points at are not - see [AVOBaseURL].
type Webcam struct {
	Code        string
	Name        string
	ExternalURL string
	// Timezone can be useful when Sun is not set.
	Timezone  string
	Latitude  float64
	Longitude float64
	// Elevation is in meters, Bearing in degrees.
	Elevation float64
	Bearing   float64
	// FAA tells whether the webcam belongs to the Federal Aviation Administration.
	FAA bool

	// VNum and VName are the number and name the Smithsonian Institution gives
	// to the volcano the webcam looks at, both empty when it looks at none.
	VNum  string
	VName string

	HasImages  bool
	ImageTotal int
	// FirstImage, LastImage and NewestImage are zero for a webcam without images.
	// The API has lost the date of a few images, their time is zero as well.
	FirstImage  time.Time
	LastImage   time.Time
	NewestImage Image

	ClearImageURL         string
	CurrentImageURL       string
	CurrentMediumImageURL string
	CurrentThumbImageURL  string

	Sun Sun
}

func (w *Webcam) UnmarshalJSON(b []byte) error {
	var wire struct {
		Code                  string  `json:"webcamCode"`
		Name                  string  `json:"webcamName"`
		ExternalURL           string  `json:"externalUrl"`
		Timezone              string  `json:"timezone"`
		Latitude              float64 `json:"latitude"`
		Longitude             float64 `json:"longitude"`
		Elevation             float64 `json:"elevationM"`
		Bearing               float64 `json:"bearingDeg"`
		FAA                   yesNo   `json:"faaInd"`
		VNum                  string  `json:"vnum"`
		VName                 string  `json:"vName"`
		HasImages             yesNo   `json:"hasImages"`
		ImageTotal            int     `json:"imageTotal"`
		FirstImage            int64   `json:"firstImageTimestamp"`
		LastImage             int64   `json:"lastImageTimestamp"`
		NewestImage           Image   `json:"newestImage"`
		ClearImageURL         string  `json:"clearImageUrl"`
		CurrentImageURL       string  `json:"currentImageUrl"`
		CurrentMediumImageURL string  `json:"currentMediumImageUrl"`
		CurrentThumbImageURL  string  `json:"currentThumbImageUrl"`
		Sun                   Sun     `json:"suninfo"`
	}
	if err := json.Unmarshal(b, &wire); err != nil {
		return err
	}
	*w = Webcam{
		Code:        wire.Code,
		Name:        wire.Name,
		ExternalURL: wire.ExternalURL,
		Timezone:    wire.Timezone,
		Latitude:    wire.Latitude,
		Longitude:   wire.Longitude,
		Elevation:   wire.Elevation,
		Bearing:     wire.Bearing,
		FAA:         bool(wire.FAA),
		VNum:        wire.VNum,
		VName:       wire.VName,
		HasImages:   bool(wire.HasImages),
		ImageTotal:  wire.ImageTotal,
		// The API also sends these as dates, but as the current date for a
		// webcam without images.
		FirstImage:            unix(wire.FirstImage),
		LastImage:             unix(wire.LastImage),
		NewestImage:           wire.NewestImage,
		ClearImageURL:         wire.ClearImageURL,
		CurrentImageURL:       wire.CurrentImageURL,
		CurrentMediumImageURL: wire.CurrentMediumImageURL,
		CurrentThumbImageURL:  wire.CurrentThumbImageURL,
		Sun:                   wire.Sun,
	}
	// The newest image comes without its sun data, the one of the webcam is
	// close enough to tell day from night.
	sun := w.Sun
	sun.Time = w.NewestImage.Time
	w.NewestImage.TimeOfDay = cmp.Or(sun.TimeOfDay(), w.NewestImage.TimeOfDay)
	return nil
}

// Webcam returns a single webcam. An unknown code gives [ErrRejected].
func (c *Client) Webcam(ctx context.Context, code string) (Webcam, error) {
	res, err := get[struct {
		Webcam Webcam `json:"webcam"`
	}](ctx, c, "/webcamApi/webcam/"+url.PathEscape(code))
	return res.Webcam, err
}

// Webcams returns the whole webcam catalog.
func (c *Client) Webcams(ctx context.Context) ([]Webcam, error) {
	res, err := get[struct {
		Webcams []Webcam `json:"webcams"`
	}](ctx, c, "/webcamApi/webcams")
	return res.Webcams, err
}

// DistanceTo returns the distance in kilometers between the webcam and a point.
func (w Webcam) DistanceTo(latitude, longitude float64) float64 {
	const earthRadius = 6371
	rad := func(deg float64) float64 { return deg * math.Pi / 180 }

	// Haversine formula.
	dLat, dLong := rad(latitude-w.Latitude), rad(longitude-w.Longitude)
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(rad(w.Latitude))*math.Cos(rad(latitude))*math.Sin(dLong/2)*math.Sin(dLong/2)
	return 2 * earthRadius * math.Asin(math.Sqrt(a))
}

// Near returns the webcams within radius kilometers of a point, nearest
// first. It is the precise alternative to [Client.WebcamsGeoJSON], to apply to
// what [Client.Webcams] returns. Webcams without coordinates are left out.
func Near(webcams []Webcam, latitude, longitude, radius float64) []Webcam {
	var near []Webcam
	for _, w := range webcams {
		located := w.Latitude != 0 || w.Longitude != 0
		if located && w.DistanceTo(latitude, longitude) <= radius {
			near = append(near, w)
		}
	}
	slices.SortStableFunc(near, func(a, b Webcam) int {
		return cmp.Compare(a.DistanceTo(latitude, longitude), b.DistanceTo(latitude, longitude))
	})
	return near
}

// Volcano is a volcano and the webcams looking at it, see [Volcanoes].
type Volcano struct {
	VNum    string
	Name    string
	Webcams []Webcam
}

// Volcanoes groups webcams by the volcano they look at, sorted by name. The
// webcams looking at no volcano are left out.
//
// The catalog doesn't always spell a volcano the same way - Mount Rainier is
// also Mt. Rainier - so Name is the spelling most of its webcams use.
func Volcanoes(webcams []Webcam) []Volcano {
	var volcanoes []Volcano
	index := make(map[string]int)
	for _, w := range webcams {
		if w.VNum == "" {
			continue
		}
		i, ok := index[w.VNum]
		if !ok {
			i = len(volcanoes)
			index[w.VNum] = i
			volcanoes = append(volcanoes, Volcano{VNum: w.VNum})
		}
		volcanoes[i].Webcams = append(volcanoes[i].Webcams, w)
	}

	for i, v := range volcanoes {
		spellings := make(map[string]int)
		for _, w := range v.Webcams {
			spellings[w.VName]++
			if n, best := spellings[w.VName], spellings[volcanoes[i].Name]; n > best {
				volcanoes[i].Name = w.VName
			}
		}
	}

	slices.SortFunc(volcanoes, func(a, b Volcano) int { return cmp.Compare(a.Name, b.Name) })
	return volcanoes
}

// GeoArea is the bounding box of a [Client.WebcamsGeoJSON] query. The API
// treats an omitted bound as 0, so the zero GeoArea selects the handful of
// webcams sitting at the origin rather than all of them.
type GeoArea struct {
	Lat1, Lat2   float64
	Long1, Long2 float64
}

// WebcamsGeoJSON returns the webcams within area as a GeoJSON feature
// collection, ready to hand to a map.
//
// To work with the webcams themselves, filter [Client.Webcams] instead: the
// API rounds the GeoJSON coordinates to the degree, and leaves out the webcams
// without coordinates along with some of their fields.
func (c *Client) WebcamsGeoJSON(ctx context.Context, area GeoArea) ([]byte, error) {
	format := func(f float64) string {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return c.read(ctx, c.baseURL+"/webcamApi/geojson?lat1="+format(area.Lat1)+"&lat2="+format(area.Lat2)+
		"&long1="+format(area.Long1)+"&long2="+format(area.Long2))
}

// WebcamInput is the payload [Client.CreateOrUpdateWebcam] sends. Only Code and
// Name are required, but Latitude and Longitude are needed for the API to tell
// daytime images from nighttime ones. VNum and VName are also what
// [Client.AssignVolcano] sets.
type WebcamInput struct {
	Code        string  `json:"webcamCode"`
	Name        string  `json:"webcamName"`
	ExternalURL string  `json:"externalUrl"`
	VNum        string  `json:"vnum"`
	VName       string  `json:"vName"`
	Latitude    float64 `json:"latitude,string"`
	Longitude   float64 `json:"longitude,string"`
	Elevation   float64 `json:"elevationM,string"`
	Bearing     float64 `json:"bearingDeg,string"`
	FAA         bool    `json:"-"`
}

func (w WebcamInput) MarshalJSON() ([]byte, error) {
	type plain WebcamInput
	return json.Marshal(struct {
		plain
		FAA yesNo `json:"faaInd"`
	}{plain(w), yesNo(w.FAA)})
}

// CreateOrUpdateWebcam creates the webcam if its code is unknown, updates it
// otherwise. The code is part of the image paths and can't be changed once the
// webcam is created.
//
// Requires [WithCredentials]. The API doesn't document a response payload, so
// the body is returned as is.
func (c *Client) CreateOrUpdateWebcam(ctx context.Context, webcam WebcamInput) ([]byte, error) {
	return c.writeJSON(ctx, http.MethodPost, "/webcamApi/webcam", webcam)
}

// RefreshAllWebcams refreshes the [Webcam.HasImages] and [Webcam.NewestImage]
// values of every webcam.
//
// Requires [WithCredentials]. The API doesn't document a response payload, so
// the body is returned as is.
func (c *Client) RefreshAllWebcams(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/webcamApi/refreshAll", nil)
}

// AssignClearImage copies one of the webcam images to the clear image directory,
// which fills [Webcam.ClearImageURL] and enables the clear image slider in the
// webcam viewer. The identifier is either [Image.ID] or [Image.MD5].
//
// Requires [WithCredentials]. The API doesn't document a response payload, so
// the body is returned as is.
func (c *Client) AssignClearImage(ctx context.Context, webcamCode, imageIdentifier string) ([]byte, error) {
	path := fmt.Sprintf("/webcamApi/assignClearImage/%s/%s", url.PathEscape(webcamCode), url.PathEscape(imageIdentifier))
	return c.do(ctx, http.MethodGet, path, nil)
}

// AssignVolcano sets [Webcam.VNum] and [Webcam.VName].
//
// Requires [WithCredentials]. The API doesn't document a response payload, so
// the body is returned as is.
func (c *Client) AssignVolcano(ctx context.Context, webcamCode, vNum, vName string) ([]byte, error) {
	return c.writeJSON(ctx, http.MethodPost, "/webcamApi/assignVolcano", struct {
		Code  string `json:"webcamCode"`
		VNum  string `json:"vnum"`
		VName string `json:"vName"`
	}{webcamCode, vNum, vName})
}
