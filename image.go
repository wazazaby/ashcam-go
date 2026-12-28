package ashcam

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Image is one webcam image. MD5 identifies it across instances, ID does not,
// see [AVOBaseURL].
type Image struct {
	ID         int
	MD5        string
	WebcamCode string
	URL        string
	// Time is when the image was taken.
	Time time.Time
	// Newest tells whether this is the latest image of its webcam.
	Newest    bool
	TimeOfDay TimeOfDay
	Interest  Interest
	Sun       Sun
}

func (i *Image) UnmarshalJSON(b []byte) error {
	// What the API serializes in place of the newest image of a webcam
	// without images.
	if string(b) == `[]` {
		*i = Image{}
		return nil
	}

	var wire struct {
		ID         int       `json:"imageId"`
		MD5        string    `json:"md5"`
		WebcamCode string    `json:"webcamCode"`
		URL        string    `json:"imageUrl"`
		Time       int64     `json:"imageTimestamp"`
		Newest     yesNo     `json:"newestForWebcam"`
		TimeOfDay  TimeOfDay `json:"isNighttimeInd"`
		Interest   Interest  `json:"interestingCode"`
		Sun        Sun       `json:"suninfo"`
	}
	if err := json.Unmarshal(b, &wire); err != nil {
		return err
	}
	*i = Image{
		ID:         wire.ID,
		MD5:        wire.MD5,
		WebcamCode: wire.WebcamCode,
		URL:        wire.URL,
		Time:       unix(wire.Time),
		Newest:     bool(wire.Newest),
		TimeOfDay:  cmp.Or(wire.Sun.TimeOfDay(), wire.TimeOfDay),
		Interest:   wire.Interest,
		Sun:        wire.Sun,
	}
	return nil
}

type imagesResponse struct {
	Images []Image `json:"images"`
}

// ImageQuery narrows what [Client.Images] returns. The zero value asks for
// every image of the webcam, newest first.
type ImageQuery struct {
	// Since and Until bound when the images were taken. A zero Since goes back
	// to the first image, a zero Until up to now.
	Since, Until time.Time
	// Limit is the number of images to return, 0 for all of them.
	Limit int
	// OldestFirst returns the oldest images first instead of the newest. The
	// API can't combine it with a Limit, so [Client.Images] then downloads the
	// whole range before cutting it, and a busy webcam weighs 13 MB a month:
	// keep the range short, or use [Client.ImagesSeq].
	OldestFirst bool
}

// Images returns the images of a webcam. An unknown code gives [ErrRejected].
func (c *Client) Images(ctx context.Context, webcamCode string, query ImageQuery) ([]Image, error) {
	var since int64
	if !query.Since.IsZero() {
		since = query.Since.Unix()
	}
	until := cmp.Or(query.Until, time.Now()).Unix()

	order, limit := "newestFirst", query.Limit
	if query.OldestFirst {
		order, limit = "oldestFirst", 0
	}

	res, err := get[imagesResponse](ctx, c,
		fmt.Sprintf("/imageApi/webcam/%s/%d/%d/%s/%d", url.PathEscape(webcamCode), since, until, order, limit))
	if err != nil {
		return nil, err
	}

	if query.Limit > 0 && len(res.Images) > query.Limit {
		res.Images = res.Images[:query.Limit]
	}
	return res.Images, nil
}

// ImagesSeq is [Client.Images] for the ranges too long to load at once: it
// walks the range a stretch at a time, a day to begin with, and only asks for
// the next stretch once the images of the current one are consumed. Stopping
// the iteration stops the requests, and so does reaching query.Limit.
//
// A failed request is yielded as the error of a zero [Image] and ends the
// iteration.
func (c *Client) ImagesSeq(ctx context.Context, webcamCode string, query ImageQuery) iter.Seq2[Image, error] {
	return func(yield func(Image, error) bool) {
		hi := cmp.Or(query.Until, time.Now()).Unix()

		var lo int64
		if !query.Since.IsZero() {
			lo = query.Since.Unix()
		} else {
			webcam, err := c.Webcam(ctx, webcamCode)
			if err != nil {
				yield(Image{}, err)
				return
			}
			if !webcam.FirstImage.IsZero() {
				lo = webcam.FirstImage.Unix()
			}
		}

		// Without a known first image there is nowhere to start walking from,
		// the whole range is then a single stretch.
		stretch := int64(24 * 60 * 60)
		if lo == 0 {
			stretch = hi + 1
		}

		yielded := 0
		for lo <= hi {
			from, to := lo, min(lo+stretch-1, hi)
			if !query.OldestFirst {
				from, to = max(hi-stretch+1, lo), hi
			}

			images, err := c.Images(ctx, webcamCode, ImageQuery{
				Since:       time.Unix(from, 0),
				Until:       time.Unix(to, 0),
				OldestFirst: query.OldestFirst,
			})
			if err != nil {
				yield(Image{}, err)
				return
			}
			for _, image := range images {
				if !yield(image, nil) {
					return
				}
				if yielded++; yielded == query.Limit {
					return
				}
			}

			// Both bounds of a range are inclusive.
			if query.OldestFirst {
				lo = to + 1
			} else {
				hi = from - 1
			}
			// Quiet stretches are crossed in bigger steps, busy ones in smaller.
			switch {
			case len(images) < 500:
				stretch *= 2
			case len(images) > 5000:
				stretch = max(stretch/2, 1)
			}
		}
	}
}

// Watch yields the images of a webcam as they are published, checking for new
// ones every interval, until ctx is done or the iteration is stopped.
//
// A failed check is yielded as the error of a zero [Image] and doesn't end the
// watch, except the first one: it is what an unknown webcam code fails.
func (c *Client) Watch(ctx context.Context, webcamCode string, interval time.Duration) iter.Seq2[Image, error] {
	return func(yield func(Image, error) bool) {
		// Starting from the newest image, not from now, keeps the images taken
		// before the watch began and published after.
		newest, err := c.Images(ctx, webcamCode, ImageQuery{Limit: 1})
		if err != nil {
			yield(Image{}, err)
			return
		}
		since := time.Now()
		if len(newest) > 0 {
			since = newest[0].Time.Add(time.Second)
		}

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}

			images, err := c.Images(ctx, webcamCode, ImageQuery{Since: since, OldestFirst: true})
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				if !yield(Image{}, err) {
					return
				}
				continue
			}
			for _, image := range images {
				if !yield(image, nil) {
					return
				}
				since = image.Time.Add(time.Second)
			}
		}
	}
}

// Download returns the content of an image, a JPEG, from its URL: [Image.URL],
// [Webcam.ClearImageURL] or one of the current image URLs of a [Webcam]. Like
// the other reads, it tries up to three times.
func (c *Client) Download(ctx context.Context, imageURL string) ([]byte, error) {
	return c.read(ctx, imageURL)
}

// RecentImages returns the limit most recent images, regardless of webcam.
func (c *Client) RecentImages(ctx context.Context, limit int) ([]Image, error) {
	res, err := get[imagesResponse](ctx, c, "/imageApi/recent/"+strconv.Itoa(limit))
	return res.Images, err
}

// InterestingImages returns the images flagged [Interesting] in the last
// daysOld days, or all of them when daysOld is 0.
func (c *Client) InterestingImages(ctx context.Context, daysOld int) ([]Image, error) {
	path := "/imageApi/interesting"
	if daysOld != 0 {
		path += "/" + strconv.Itoa(daysOld)
	}
	res, err := get[imagesResponse](ctx, c, path)
	return res.Images, err
}

// UninterestingImages returns the images flagged [Uninteresting] in the last
// daysOld days. They're far more numerous than the interesting ones, so the API
// has no way to ask for all of them.
func (c *Client) UninterestingImages(ctx context.Context, daysOld int) ([]Image, error) {
	res, err := get[imagesResponse](ctx, c, "/imageApi/uninteresting/"+strconv.Itoa(daysOld))
	return res.Images, err
}

// SetInterest flags whether an image displays volcanic activity. [Interesting]
// images are never purged, see [Client.PurgeImages].
//
// The identifier is either [Image.ID] or [Image.MD5], the latter being the one
// that survives switching instance - see [AVOBaseURL].
//
// Requires [WithCredentials]. The API doesn't document a response payload, so
// the body is returned as is.
func (c *Client) SetInterest(ctx context.Context, imageIdentifier string, interest Interest) ([]byte, error) {
	path := fmt.Sprintf("/imageApi/interestingCode/%s/%s", url.PathEscape(imageIdentifier), interest.code())
	return c.do(ctx, http.MethodPut, path, nil)
}

// ImageUpload is the image [Client.UploadImage] adds to a webcam.
type ImageUpload struct {
	Image      io.Reader
	WebcamCode string
	// FileName is optional and defaults to image.jpg.
	FileName string
	Time     time.Time
	Interest Interest
	// NotNewest keeps the newest webcam image unchanged and defers the webcam
	// statistics to the slower periodic process. Intended for backfilling old
	// images - uploading them too quickly may deadlock the API database.
	NotNewest bool
}

// UploadImage adds a new image to a webcam.
//
// Requires [WithCredentials]. The API doesn't document a response payload, so
// the body is returned as is.
func (c *Client) UploadImage(ctx context.Context, upload ImageUpload) ([]byte, error) {
	var buf bytes.Buffer

	w := multipart.NewWriter(&buf)
	w.WriteField("webcamCode", upload.WebcamCode)
	w.WriteField("imageTimestamp", strconv.FormatInt(upload.Time.Unix(), 10))
	w.WriteField("interestingCode", upload.Interest.code())
	w.WriteField("notNewest", yesNo(upload.NotNewest).String())

	part, err := w.CreateFormFile("file", cmp.Or(upload.FileName, "image.jpg"))
	if err != nil {
		return nil, fmt.Errorf("unable to create image upload part: %w", err)
	}

	if _, err := io.Copy(part, upload.Image); err != nil {
		return nil, fmt.Errorf("unable to write image upload part: %w", err)
	}

	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("unable to close image upload writer: %w", err)
	}

	return c.do(ctx, http.MethodPost, "/imageApi/uploadImage", &requestBody{reader: &buf, contentType: w.FormDataContentType()})
}
