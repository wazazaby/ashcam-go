# ashcam-go

Go client for the USGS ASHCAM API -> https://avo-volcview.wr.usgs.gov/ashcam-api/. Standard library only.

```go
client := ashcam.NewClient()

webcams, err := client.Webcams(ctx)
images, err := client.Images(ctx, "akunIsland-N", ashcam.ImageQuery{
    Since: time.Now().AddDate(0, 0, -7),
    Limit: 10,
})
```

Dates are `time.Time` in UTC, zero when the API has none to give. An image knows
its `TimeOfDay` (`ashcam.Day`, `ashcam.Night`) and its `Interest`
(`ashcam.Interesting` when it shows volcanic activity).

Every write and admin endpoint needs credentials:

```go
client := ashcam.NewClient(ashcam.WithCredentials(username, password))

_, err := client.UploadImage(ctx, ashcam.ImageUpload{
    WebcamCode: "akunIsland-N",
    Time:       time.Now(),
    Image:      file,
})
```

Those endpoints have no documented response payload, so they return the raw body
as `[]byte`.

The API runs on two instances, and they are not interchangeable. Both serve the
same webcam catalog, but each has its own database: `DefaultBaseURL` (the
default) keeps the full image archive, while `AVOBaseURL` - the Alaska Volcano
Observatory one - only keeps a deep archive for the Alaska and Yellowstone
webcams, and its image IDs are unrelated to the other instance's.

```go
client := ashcam.NewClient(ashcam.WithBaseURL(ashcam.AVOBaseURL))
```

## What the client handles for you

The API is flaky and has a few traps, all verified against the live instances:

- about one request in ten hangs for 20 seconds then fails with a 522. Read
  methods try up to three times, and the default HTTP client gives up on a
  request whose headers take more than 15 seconds. Write methods are never
  retried. Bring your own `*http.Client` with `WithHTTPClient` for other timeouts.
- an unknown webcam code or image identifier is answered with an empty 500, not
  a 404. That is `ashcam.ErrRejected`, and it is not retried.
- `OldestFirst` with a `Limit` is a 500 on the API side, so the client downloads
  the whole range and cuts it itself. Keep the range short.
- a webcam without images comes with today as its first and last image dates.
  `Webcam.FirstImage` and `Webcam.LastImage` are zero instead.

A non 2xx response gives an `*ashcam.APIError`, which matches
`ashcam.ErrNotAuthorized` on 401/403, `ashcam.ErrNotFound` on 404 and
`ashcam.ErrRejected` on an empty 500:

```go
if apiErr, ok := errors.AsType[*ashcam.APIError](err); ok {
    log.Printf("%s failed with %d: %s", apiErr.URL, apiErr.StatusCode, apiErr.Body)
}
```
