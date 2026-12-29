# ashcam-go

Go client for the [USGS Ashcam API](https://volcview.wr.usgs.gov/ashcam-api/): volcano webcams and their images. Go 1.27+, standard library only.

    go get github.com/wazazaby/ashcam-go

```go
client := ashcam.NewClient()

webcams, err := client.Webcams(ctx)
images, err := client.Images(ctx, "akunIsland-N", ashcam.ImageQuery{
    Since: time.Now().AddDate(0, 0, -7),
    Limit: 10,
})
```

## Reads

| Call | Returns |
| --- | --- |
| `Webcams`, `Webcam` | the catalog, or one webcam |
| `Images` | the images of a webcam, newest first, narrowed by `ImageQuery` |
| `ImagesSeq` | the same as an iterator, a stretch at a time |
| `RecentImages`, `InterestingImages`, `UninterestingImages` | images across all webcams |
| `Watch` | an iterator over the new images of a webcam, polled at an interval |
| `Download` | the bytes behind an image URL |
| `WebcamsGeoJSON` | the catalog as raw GeoJSON |

Helpers that make no request:

```go
volcanoes := ashcam.Volcanoes(webcams)             // the catalog by volcano
near := ashcam.Near(webcams, 19.421, -155.287, 30) // within 30 km, nearest first
km := webcam.DistanceTo(19.421, -155.287)
day := webcam.Sun.TimeOfDay() == ashcam.Day        // right now at the webcam
length := webcam.Sun.Daylight()
```

Dates are `time.Time`, zero when the API has none. An image has a `TimeOfDay` (`Day`, `Night`, `UnknownTimeOfDay`) and an `Interest`.

## Clarity

A night image is black and a foggy one shows nothing. The `clarity` package tells them from a view, from the image or from its thumbnail:

```go
import "github.com/wazazaby/ashcam-go/clarity"

picture, _ := jpeg.Decode(bytes.NewReader(data))
shows := clarity.Detail(picture) // 0 black, around 3 fog, clarity.Clear or more a view
```

## Writes

Every write and admin call needs credentials and returns the raw response body:

```go
client := ashcam.NewClient(ashcam.WithCredentials(username, password))

_, err := client.UploadImage(ctx, ashcam.ImageUpload{
    WebcamCode: "akunIsland-N",
    Time:       time.Now(),
    Image:      file,
})
```

## Options

- `WithBaseURL`: `DefaultBaseURL` or `AVOBaseURL`. Both serve the same catalog from separate databases, so image IDs differ between them. `Image.MD5` is the same on both.
- `WithCredentials`: sent only to the base URL, never to an image URL elsewhere.
- `WithHTTPClient`: the default one gives up when response headers take more than 15 seconds.

## Errors

A non 2xx response is an `*ashcam.APIError` with `Method`, `URL`, `StatusCode` and `Body`. It matches:

- `ashcam.ErrNotAuthorized` on 401 and 403
- `ashcam.ErrNotFound` on 404
- `ashcam.ErrRejected` on an empty 500, which is how the API answers an unknown webcam code or image identifier

```go
if apiErr, ok := errors.AsType[*ashcam.APIError](err); ok {
    log.Printf("%s failed with %d: %s", apiErr.URL, apiErr.StatusCode, apiErr.Body)
}
```

A request cut short by its context returns an error that wraps the context's cause.

## API quirks the client handles

- About one request in ten hangs, then fails with a 522. Reads try three times, 250 ms then 500 ms apart. Writes and `ErrRejected` are never retried.
- `OldestFirst` with a `Limit` is a 500 on the API side. `Images` downloads the whole range and cuts it itself: keep the range short or use `ImagesSeq`.
- The API flags an image as night against the sunrise and sunset of its UTC date, so afternoons west of Greenwich are flagged as night. `Image.TimeOfDay` is corrected from the sun data of the image, or of its webcam for `Webcam.NewestImage`.
- 95 of the 467 webcams have no coordinates (December 2026). They have no sun data, their `TimeOfDay` is the API's flag, and `Near` leaves them out.
- A webcam without images comes with today as its first and last image dates. `Webcam.FirstImage` and `Webcam.LastImage` are zero instead.
- The API keeps about a month of images.
