package ashcam

import (
	"encoding/json"
	"time"
)

// unix converts the Unix timestamps of the API, which sends 0 or null when it
// has no date to give.
func unix(sec int64) time.Time {
	if sec == 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0).UTC()
}

// yesNo is a boolean the API serializes as "Y" or "N".
type yesNo bool

func (y *yesNo) UnmarshalJSON(b []byte) error {
	*y = string(b) == `"Y"`
	return nil
}

func (y yesNo) String() string {
	if y {
		return "Y"
	}
	return "N"
}

func (y yesNo) MarshalJSON() ([]byte, error) {
	return []byte(`"` + y.String() + `"`), nil
}

// TimeOfDay tells whether an image was taken by day or by night, which the API
// only knows for the webcams it has coordinates for.
//
// The indicator of the API is wrong for part of each day, see [Sun.TimeOfDay].
// An [Image] is corrected from the [Sun] it comes with, the newest image of a
// [Webcam] from the one of its webcam.
type TimeOfDay uint8

const (
	UnknownTimeOfDay TimeOfDay = iota
	Day
	Night
)

func (t TimeOfDay) String() string {
	switch t {
	case Day:
		return "day"
	case Night:
		return "night"
	default:
		return "unknown"
	}
}

// UnmarshalJSON decodes the nighttime indicator of the API: "Y", "N" or "?".
func (t *TimeOfDay) UnmarshalJSON(b []byte) error {
	switch string(b) {
	case `"Y"`:
		*t = Night
	case `"N"`:
		*t = Day
	default:
		*t = UnknownTimeOfDay
	}
	return nil
}

// Interest tells whether an image displays volcanic activity. [Interesting]
// images are never purged, see [Client.PurgeImages].
type Interest uint8

const (
	UnknownInterest Interest = iota
	Interesting
	Uninteresting
)

func (i Interest) String() string {
	switch i {
	case Interesting:
		return "interesting"
	case Uninteresting:
		return "uninteresting"
	default:
		return "unknown"
	}
}

// code is the letter the API knows the interest by.
func (i Interest) code() string {
	switch i {
	case Interesting:
		return "V"
	case Uninteresting:
		return "N"
	default:
		return "U"
	}
}

// UnmarshalJSON decodes the interesting code of the API: "V", "N" or "U".
func (i *Interest) UnmarshalJSON(b []byte) error {
	switch string(b) {
	case `"V"`:
		*i = Interesting
	case `"N"`:
		*i = Uninteresting
	default:
		*i = UnknownInterest
	}
	return nil
}

// Sun is the daylight state at a webcam's location. It is the zero value when
// the API doesn't know the coordinates, [Webcam.Timezone] is then the fallback.
type Sun struct {
	Timezone string
	// Time is the moment Sunrise and Sunset were computed for: when the image
	// was taken, or now for a webcam.
	Time time.Time
	// Sunrise and Sunset are the civil twilight ones.
	Sunrise time.Time
	Sunset  time.Time
}

// TimeOfDay tells whether Time is by day or by night, and so whether it is
// currently day at a webcam.
//
// The API computes Sunrise and Sunset for the UTC date of Time, not for the
// local day: west of Greenwich they are the next ones for the whole afternoon.
// Only their time of day is used here, they move by a few minutes a day.
func (s Sun) TimeOfDay() TimeOfDay {
	if s.Time.IsZero() || s.Sunrise.IsZero() || s.Sunset.IsZero() {
		return UnknownTimeOfDay
	}
	if (s.Time.Sub(s.Sunrise)%day+day)%day < s.Daylight() {
		return Day
	}
	return Night
}

const day = 24 * time.Hour

// Daylight returns how long the day lasts, from Sunrise to Sunset. The API can
// give the sunset before the sunrise, see [Sun.TimeOfDay].
func (s Sun) Daylight() time.Duration {
	return (s.Sunset.Sub(s.Sunrise)%day + day) % day
}

func (s *Sun) UnmarshalJSON(b []byte) error {
	var wire struct {
		Timezone string `json:"timezone"`
		Time     int64  `json:"time_in_unixtime"`
		Sunrise  int64  `json:"civil_twilight_sunrise_unixtime"`
		Sunset   int64  `json:"civil_twilight_sunset_unixtime"`
	}
	if err := json.Unmarshal(b, &wire); err != nil {
		return err
	}
	*s = Sun{
		Timezone: wire.Timezone,
		Time:     unix(wire.Time),
		Sunrise:  unix(wire.Sunrise),
		Sunset:   unix(wire.Sunset),
	}
	return nil
}
