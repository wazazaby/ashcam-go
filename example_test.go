package ashcam_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	ashcam "github.com/wazazaby/ashcam-go"
)

// The examples that call the API are compiled but not run.

func Example() {
	ctx := context.Background()
	client := ashcam.NewClient()

	webcams, err := client.Webcams(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, v := range ashcam.Volcanoes(webcams) {
		fmt.Println(v.Name, len(v.Webcams))
	}
}

func ExampleClient_Images() {
	client := ashcam.NewClient()

	// The ten newest images of the last week.
	images, err := client.Images(context.Background(), "akunIsland-N", ashcam.ImageQuery{
		Since: time.Now().AddDate(0, 0, -7),
		Limit: 10,
	})
	if apiErr, ok := errors.AsType[*ashcam.APIError](err); ok {
		fmt.Println(apiErr.StatusCode, errors.Is(err, ashcam.ErrRejected))
		return
	}
	for _, image := range images {
		fmt.Println(image.Time, image.TimeOfDay, image.URL)
	}
}

func ExampleClient_ImagesSeq() {
	client := ashcam.NewClient()

	// Every image the API holds, a stretch at a time.
	for image, err := range client.ImagesSeq(context.Background(), "kilauea-kw-cam", ashcam.ImageQuery{OldestFirst: true}) {
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(image.Time)
	}
}

func ExampleClient_Watch() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	client := ashcam.NewClient()

	for image, err := range client.Watch(ctx, "kilauea-kw-cam", time.Minute) {
		if err != nil {
			fmt.Println(err)
			continue
		}
		jpeg, err := client.Download(ctx, image.URL)
		fmt.Println(image.Time, len(jpeg), err)
	}
}

func ExampleClient_UploadImage() {
	client := ashcam.NewClient(ashcam.WithCredentials("username", "password"))

	var jpeg []byte
	_, err := client.UploadImage(context.Background(), ashcam.ImageUpload{
		WebcamCode: "akunIsland-N",
		Time:       time.Now(),
		Image:      bytes.NewReader(jpeg),
	})
	fmt.Println(errors.Is(err, ashcam.ErrNotAuthorized))
}

func ExampleNear() {
	webcams := []ashcam.Webcam{
		{Code: "anchorage", Latitude: 61.2, Longitude: -149.9},
		{Code: "kilauea-east", Latitude: 19.42, Longitude: -155.25},
		{Code: "kilauea-west", Latitude: 19.42, Longitude: -155.29},
		{Code: "nowhere"},
	}

	// Within 30 km of the summit of Kilauea, nearest first.
	for _, w := range ashcam.Near(webcams, 19.421, -155.287, 30) {
		fmt.Printf("%s %.1f km\n", w.Code, w.DistanceTo(19.421, -155.287))
	}
	// Output:
	// kilauea-west 0.3 km
	// kilauea-east 3.9 km
}

func ExampleVolcanoes() {
	webcams := []ashcam.Webcam{
		{Code: "kw", VNum: "332010", VName: "Kilauea"},
		{Code: "spurr", VNum: "313040", VName: "Spurr"},
		{Code: "k2", VNum: "332010", VName: "Kilauea"},
		{Code: "airport"},
	}

	for _, v := range ashcam.Volcanoes(webcams) {
		fmt.Println(v.Name, len(v.Webcams))
	}
	// Output:
	// Kilauea 2
	// Spurr 1
}

func ExampleSun() {
	noon := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	sun := ashcam.Sun{Time: noon, Sunrise: noon.Add(-7 * time.Hour), Sunset: noon.Add(8 * time.Hour)}

	fmt.Println(sun.TimeOfDay() == ashcam.Day, sun.Daylight())
	// Output:
	// true 15h0m0s
}
