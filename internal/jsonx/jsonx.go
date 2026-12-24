// Package jsonx reads JSON from the UI, the database and project files, where a number may have decimals although
// SoapDeck works with whole ones: a 0.5 typed as a delay must not make a whole workspace unreadable.
package jsonx

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"reflect"
	"strconv"
	"strings"
)

// maxFixes bounds the work for a file that is full of such numbers.
const maxFixes = 100

// Unmarshal is json.Unmarshal, except that decimals are rounded where a whole number is needed, and numbers that are
// too large become the largest one that fits in 32 bits.
func Unmarshal(data []byte, v any) error {
	for i := 0; ; i++ {
		err := json.Unmarshal(data, v)
		var te *json.UnmarshalTypeError
		if err == nil || !errors.As(err, &te) || i == maxFixes {
			return err
		}
		number, isNumber := strings.CutPrefix(te.Value, "number ")
		if !isNumber || te.Type.Kind() < reflect.Int || te.Type.Kind() > reflect.Uint64 {
			return err
		}
		f, perr := strconv.ParseFloat(number, 64)
		if perr != nil && !errors.Is(perr, strconv.ErrRange) {
			return err
		}
		low := float64(math.MinInt32)
		if te.Type.Kind() >= reflect.Uint {
			low = 0
		}
		whole := strconv.FormatInt(int64(math.Round(min(max(f, low), math.MaxInt32))), 10)
		end := min(int(te.Offset)+1, len(data)) // the number ends at the offset or right before it
		at := strings.LastIndex(string(data[:end]), number)
		if at < 0 || whole == number {
			return err
		}
		data = append(append(append([]byte{}, data[:at]...), whole...), data[at+len(number):]...)
	}
}

// Decode reads all of r into v like Unmarshal.
func Decode(r io.Reader, v any) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	return Unmarshal(data, v)
}
