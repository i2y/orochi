package speedate

// This file translates tests/main.rs of the crate speedate 0.18.0; Go's time
// package stands in for the crate chrono. The files in testdata are the crate's.

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func parse(typ, s string) (fmt.Stringer, ParseError) {
	switch typ {
	case "Date":
		return result(ParseDate(s, DateConfig{}))
	case "Time":
		return result(ParseTime(s, TimeConfig{}))
	case "DateTime":
		return result(ParseDateTime(s, DateTimeConfig{}))
	}
	return result(ParseDuration(s, TimeConfig{}))
}

func result[T fmt.Stringer](v T, e ParseError) (fmt.Stringer, ParseError) { return v, e }

func must[T any](v T, e ParseError) T {
	if e != NoError {
		panic(e.String())
	}
	return v
}

func mustDate(s string) Date         { return must(ParseDate(s, DateConfig{})) }
func mustTime(s string) Time         { return must(ParseTime(s, TimeConfig{})) }
func mustDateTime(s string) DateTime { return must(ParseDateTime(s, DateTimeConfig{})) }
func mustDuration(s string) Duration { return must(ParseDuration(s, TimeConfig{})) }

func equal[T comparable](t *testing.T, what any, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%v: got %v, want %v", what, got, want)
	}
}

// ordered checks that a is less than b, and both equal to themselves.
func ordered[T interface{ Compare(T) int }](t *testing.T, a, b T) {
	t.Helper()
	if a.Compare(b) != -1 || b.Compare(a) != 1 || a.Compare(a) != 0 || b.Compare(b) != 0 {
		t.Errorf("%v is not less than %v", a, b)
	}
}

type paramTest struct {
	name, input, want string
	err               ParseError
}

var paramDateTests = []paramTest{
	// date_short_3: err => "123", TooShort;
	{"date_short_9", "2000:12:1", "", TooShort},
	{"date", "xxxx:12:31", "", InvalidCharYear},
	{"date_year_sep", "2020x12:13", "", InvalidCharDateSep},
	{"date_mo_sep", "2020-12x13", "", InvalidCharDateSep},
	{"date", "2020-13-01", "", OutOfRangeMonth},
	{"date", "2020-04-31", "", OutOfRangeDay},
	{"date_extra_space", "2020-04-01 ", "", ExtraCharacters},
	{"date_extra_xxx", "2020-04-01xxx", "", ExtraCharacters},
	// leap year dates
	{"date_simple", "2020-04-01", "2020-04-01", NoError},
	{"date_normal_not_leap", "2003-02-28", "2003-02-28", NoError},
	{"date_normal_not_leap", "2003-02-29", "", OutOfRangeDay},
	{"date_normal_leap_year", "2004-02-29", "2004-02-29", NoError},
	{"date_special_100_not_leap", "1900-02-29", "", OutOfRangeDay},
	{"date_special_400_leap", "2000-02-29", "2000-02-29", NoError},
	{"date_special_1600ad_leap", "1600-02-29", "1600-02-29", NoError},
	{"date_special_1200ad_leap", "1200-02-29", "1200-02-29", NoError},
	{"date_special_1201ad_not_leap", "1201-02-29", "", OutOfRangeDay},
	{"date_special_1202ad_not_leap", "1202-02-29", "", OutOfRangeDay},
	{"date_special_1203ad_not_leap", "1203-02-29", "", OutOfRangeDay},
	{"date_special_1204ad_leap", "1204-02-29", "1204-02-29", NoError},
	{"date_special_1300ad_not_leap", "1300-02-29", "", OutOfRangeDay},
	{"date_special_1400ad_not_leap", "1400-02-29", "", OutOfRangeDay},
	{"date_special_1500ad_not_leap", "1500-02-29", "", OutOfRangeDay},
	{"date_special_1bc_leap", "0000-02-29", "0000-02-29", NoError},
	{"date_special_1ad_not_leap", "0001-02-29", "", OutOfRangeDay},
	{"date_special_4ad_leap", "0004-02-29", "0004-02-29", NoError},
	{"date_special_100ad_not_leap", "0100-02-29", "", OutOfRangeDay},
	{"date_special_200ad_not_leap", "0200-02-29", "", OutOfRangeDay},
	{"date_special_300ad_not_leap", "0300-02-29", "", OutOfRangeDay},
	{"date_special_400ad_leap", "0400-02-29", "0400-02-29", NoError},
	{"date_special_404ad_leap", "0404-02-29", "0404-02-29", NoError},
	{"date_unix_before_watershed", "19999872000", "2603-10-10", NoError},
	{"date_unix_after_watershed", "20044800000", "1970-08-21", NoError},
	{"date_unix_too_low", "-62167219200001", "", DateTooSmall},
}

var paramTimeTests = []paramTest{
	{"time_min", "00:00:00.000000", "00:00:00", NoError},
	{"time_max", "23:59:59.999999", "23:59:59.999999", NoError},
	{"time_no_fraction", "12:13:14", "12:13:14", NoError},
	{"time_fraction_small", "12:13:14.123", "12:13:14.123000", NoError},
	{"time_no_sec", "12:13", "12:13:00", NoError},
	{"time_tz", "12:13:14z", "12:13:14Z", NoError},
	{"time", "xxx", "", TooShort},
	{"time", "xx:12", "", InvalidCharHour},
	{"time_sep_hour", "12x12", "", InvalidCharTimeSep},
	{"time", "12:x0", "", InvalidCharMinute},
	{"time_sep_min", "12:13x", "", InvalidCharTzSign},
	{"time", "12:13:x", "", InvalidCharSecond},
	{"time", "12:13:12.", "", SecondFractionMissing},
	{"time", "12:13:12.1234567", "", SecondFractionTooLong},
	{"time", "24:00:00", "", OutOfRangeHour},
	{"time", "23:60:00", "", OutOfRangeMinute},
	{"time", "23:59:60", "", OutOfRangeSecond},
	{"time_extra_x", "23:59:59xxx", "", InvalidCharTzSign},
	{"time_extra_space", "23:59:59 ", "", InvalidCharTzSign},
}

var paramDateTimeTests = []paramTest{
	{"dt_longest", "2020-01-01T12:13:14.123456−02:15", "2020-01-01T12:13:14.123456-02:15", NoError},
	{"dt_tz_negative", "2020-01-01T12:13:14-02:15", "2020-01-01T12:13:14-02:15", NoError},
	{"dt_tz_negative_10", "2020-01-01T12:13:14-11:30", "2020-01-01T12:13:14-11:30", NoError},
	{"dt_tz_no_colon", "2020-01-01T12:13:14+1234", "2020-01-01T12:13:14+12:34", NoError},
	{"dt_seconds_fraction_break", "2020-01-01 12:13:14.123z", "2020-01-01T12:13:14.123000Z", NoError},
	{"dt_seconds_fraction_comma", "2020-01-01 12:13:14,123z", "2020-01-01T12:13:14.123000Z", NoError},
	{"dt_underscore", "2020-01-01_12:13:14,123z", "2020-01-01T12:13:14.123000Z", NoError},
	{"dt_unix1", "1654646400", "2022-06-08T00:00:00", NoError},
	{"dt_unix2", "1654646404", "2022-06-08T00:00:04", NoError},
	{"dt_unix_1_neg", "-1654646400", "1917-07-27T00:00:00", NoError},
	{"dt_unix_2_neg", "-1654646404", "1917-07-26T23:59:56", NoError},
	{"dt_unix_float", "1654646404.5", "2022-06-08T00:00:04.500000", NoError},
	{"dt_unix_float_limit", "1654646404.123456", "2022-06-08T00:00:04.123456", NoError},
	{"dt_unix_float_precision", "1735624581.348192", "2024-12-31T05:56:21.348192", NoError},
	{"dt_unix_float_ms", "1654646404000.5", "2022-06-08T00:00:04.000500", NoError},
	{"dt_unix_float_ms_limit", "1654646404123.456", "2022-06-08T00:00:04.123456", NoError},
	{"dt_unix_float_ms_neg", "-1654646404.123456", "1917-07-26T23:59:55.876544", NoError},
	{"dt_unix_float_ms_neg_limit", "-1654646404000.123", "1917-07-26T23:59:55.999877", NoError},
	{"dt_unix_float_empty", "1654646404.", "2022-06-08T00:00:04", NoError},
	{"dt_unix_float_ms_empty", "1654646404000.", "2022-06-08T00:00:04", NoError},
	{"dt_unix_float_too_long", "1654646404.1234567", "", SecondFractionTooLong},
	{"dt_unix_float_ms_too_long", "1654646404123.4567", "", MillisecondFractionTooLong},
	{"dt_short_date", "xxx", "", TooShort},
	{"dt_short_time", "2020-01-01T12:0", "", TooShort},
	{"dt", "202x-01-01", "", InvalidCharYear},
	{"dt", "2020-01-01x", "", InvalidCharDateTimeSep},
	{"dt", "2020-01-01Txx:00", "", InvalidCharHour},
	{"dt_1", "2020-01-01T12:00:00x", "", InvalidCharTzSign},
	// same first byte as U+2212, different second b'\xe2\x89\x92'.decode()
	{"dt_2", "2020-01-01T12:00:00≒", "", InvalidCharTzSign},
	// same first and second bytes as U+2212, different third b'\xe2\x88\x93'.decode()
	{"dt_3", "2020-01-01T12:00:00∓", "", InvalidCharTzSign},
	{"dt", "2020-01-01T12:00:00+x", "", InvalidCharTzHour},
	{"dt", "2020-01-01T12:00:00+00x", "", InvalidCharTzMinute},
	{"dt_extra_space_z", "2020-01-01T12:00:00Z ", "", ExtraCharacters},
	{"dt_extra_space_tz1", "2020-01-01T12:00:00+00:00 ", "", ExtraCharacters},
	{"dt_extra_space_tz2", "2020-01-01T12:00:00+0000 ", "", ExtraCharacters},
	{"dt_extra_xxx", "2020-01-01T12:00:00Zxxx", "", ExtraCharacters},
	{"tz_pos_2359", "2020-01-01T12:00:00+23:59", "2020-01-01T12:00:00+23:59", NoError},
	{"tz_neg_2359", "2020-01-01T12:00:00-23:59", "2020-01-01T12:00:00-23:59", NoError},
	{"tz_60mins", "2020-01-01T12:00:00+00:60", "", OutOfRangeTzMinute},
	{"tz_pos_gt2359", "2020-01-01T12:00:00+24:00", "", OutOfRangeTz},
	{"tz_neg_gt2359", "2020-01-01T12:00:00-24:00", "", OutOfRangeTz},
	{"tz_pos_99hr", "2020-01-01T12:00:00+99:59", "", OutOfRangeTz},
	{"tz_neg_99hr", "2020-01-01T12:00:00-99:59", "", OutOfRangeTz},
}

var paramDurationTests = []paramTest{
	{"duration_too_short1", "", "", TooShort},
	{"duration_too_short2", "+", "", TooShort},
	{"duration_too_short3", "P", "", TooShort},
	{"duration_too_short4", "+PT", "", TooShort},
	{"duration_1y", "P1Y", "P1Y", NoError},
	{"duration_123y", "P123Y", "P123Y", NoError},
	{"duration_123_8y", "P123.8Y", "P123Y292D", NoError},
	{"duration_1m", "P1M", "P30D", NoError},
	{"duration_1_5m", "P1.5M", "P45D", NoError},
	{"duration_1w", "P1W", "P7D", NoError},
	{"duration_1_1w", "P1.1W", "P7DT16H48M", NoError},
	{"duration_1_123w", "P1.123W", "P7DT20H39M50.4S", NoError},
	{"duration_simple_negative", "-P1Y", "-P1Y", NoError},
	{"duration_simple_positive", "+P1Y", "P1Y", NoError},
	{"duration_fraction1", "PT0.555555S", "PT0.555555S", NoError},
	{"duration_fraction2", "P1Y1DT2H0.5S", "P1Y1DT2H0.5S", NoError},
	{"duration_1", "P1DT1S", "P1DT1S", NoError},
	{"duration_all", "P1Y2M3DT4H5M6S", "P1Y63DT4H5M6S", NoError},
	// FIXME: this is current behaviour, but we should probably error on
	// out-of order durations (not RFC3339 compliant)
	{"duration_all_wrong_order", "P3D2M1YT6S5M4H", "P1Y63DT4H5M6S", NoError},
	// FIXME: this is current behaviour, but we should probably error on
	// repeated units (not RFC3339 compliant)
	{"duration_unit_repeated", "P1Y2Y", "P3Y", NoError},
	{"duration", "PD", "", DurationInvalidNumber},
	{"duration", "P1DT1MT1S", "", DurationTRepeated},
	{"duration", "P1DT1.1M1S", "", DurationInvalidFraction},
	{"duration", "P1DT1X", "", DurationInvalidTimeUnit},
	{"duration_invalid_day_unit1", "P1X", "", DurationInvalidDateUnit},
	{"duration_invalid_day_unit2", "P1", "", DurationInvalidDateUnit},
	{"duration_time_42s", "00:00:42", "PT42S", NoError},
	{"duration_time_42s_no_leading_0", "0:00:42", "PT42S", NoError},
	{"duration_time_1m", "00:01", "PT1M", NoError},
	{"duration_time_1m_no_leading_0", "0:01:00", "PT1M", NoError},
	{"duration_time_1h_2m_3s", "01:02:03", "PT1H2M3S", NoError},
	{"duration_time_1h_2m_3s_no_leading_0", "1:02:03", "PT1H2M3S", NoError},
	{"duration_time_fraction", "00:01:03.123", "PT1M3.123S", NoError},
	{"duration_time_extra", "00:01:03.123x", "", ExtraCharacters},
	{"duration_time_timezone", "00:01:03x", "", ExtraCharacters},
	{"duration_time_more_than_24_hour", "24:01:03", "P1DT1M3S", NoError},
	{"duration_time_way_more_than_24_hour", "2400000000:01:03", "P273972Y220DT1M3S", NoError},
	{"duration_time_way_more_than_24_hour_long_fraction", "2400000000:01:03.654321", "P273972Y220DT1M3.654321S", NoError},
	{"duration_time_invalid_over_limit_hour", "100000000000:01:03", "", DurationHourValueTooLarge},
	{"duration_time_overflow_hour", "100000000000000000000000:01:03", "", DurationHourValueTooLarge},
	{"duration_time_invalid_format_hour", "1000xxx000:01:03", "", InvalidCharHour},
	{"duration_time_invalid_format_hour2", "1 10:10", "", InvalidCharHour},
	{"duration_time_invalid_minute", "00:60:03", "", OutOfRangeMinute},
	{"duration_time_invalid_second", "00:00:60", "", OutOfRangeSecond},
	{"duration_time_fraction_too_long", "00:00:00.1234567", "", SecondFractionTooLong},
	{"duration_time_fraction_missing", "00:00:00.", "", SecondFractionMissing},
	{"duration_days_1day1", "1 day", "P1D", NoError},
	{"duration_days_1day2", "1day", "P1D", NoError},
	{"duration_days_1day3", "1 day,", "P1D", NoError},
	{"duration_days_1day4", "1 day, ", "P1D", NoError},
	{"duration_days_1day5", "1days", "P1D", NoError},
	{"duration_days_1day6", "1DAYS", "P1D", NoError},
	{"duration_days_1day7", "1d", "P1D", NoError},
	{"duration_days_1day8", "1d ", "P1D", NoError},
	{"duration_days_too_short", "x", "", DurationInvalidNumber},
	{"duration_days_invalid1", "1x", "", DurationInvalidDays},
	{"duration_days_invalid2", "1dx", "", TooShort},
	{"duration_days_invalid3", "1da", "", DurationInvalidDays},
	{"duration_days_invalid4", "1", "", DurationInvalidDays},
	{"duration_days_invalid5", "1 ", "", DurationInvalidDays},
	{"duration_days_invalid6", "1 x", "", DurationInvalidDays},
	{"duration_days_neg", "-1 day", "-P1D", NoError},
	{"duration_days_pos", "+1 day", "P1D", NoError},
	{"duration_days_123days", "123days", "P123D", NoError},
	{"duration_days_time", "1 day 00:00:42", "P1DT42S", NoError},
	{"duration_days_time_no_leading_0", "1 day 1:00:42", "P1DT1H42S", NoError},
	{"duration_days_time_comma_no_leading_0", "1 day, 1:00:42", "P1DT1H42S", NoError},
	{"duration_days_time_neg", "-1 day 00:00:42", "-P1DT42S", NoError},
	{"duration_exceeds_day", "PT86500S", "P1DT1M40S", NoError},
	{"duration_days_time_too_short", "1 day 00:", "", TooShort},
	{"duration_days_time_wrong", "1 day 00:xx", "", InvalidCharMinute},
	{"duration_days_time_extra", "1 day 00:00:00.123 ", "", ExtraCharacters},
	{"duration_days_time_more_than_24_hour", "1d 24:01:03", "", DurationHourValueTooLarge},
	{"duration_overflow", "18446744073709551616 day 12:00", "", DurationValueTooLarge},
	{"duration_fuzz1", "P18446744073709551611DT8031M1M1M1M", "", DurationValueTooLarge},
	{"duration_fuzz2", "P18446744073709550PT9970442H6R15D1D", "", DurationValueTooLarge},
}

func TestParams(t *testing.T) {
	for typ, tests := range map[string][]paramTest{
		"Date": paramDateTests, "Time": paramTimeTests, "DateTime": paramDateTimeTests, "Duration": paramDurationTests,
	} {
		for _, tt := range tests {
			v, e := parse(typ, tt.input)
			got := ""
			if e == NoError {
				got = v.String()
			}
			if got != tt.want || e != tt.err {
				t.Errorf("%s %s: %q: got %q %v, want %q %v", typ, tt.name, tt.input, got, e, tt.want, tt.err)
			}
		}
	}
}

func TestDate(t *testing.T) {
	d := mustDate("2020-01-01")
	equal(t, "date", d, Date{2020, 1, 1})
	equal(t, "date", d.String(), "2020-01-01")
}

func TestDateBytesErr(t *testing.T) {
	_, e := ParseDateRFC3339(`\ud800`)
	equal(t, "short", e, TooShort)
	_, e = ParseDateRFC3339(`2000\ud800`)
	equal(t, "separator", e, InvalidCharDateSep)
}

func TestErrorStr(t *testing.T) {
	_, e := ParseDateRFC3339("123")
	equal(t, "error", e, TooShort)
	equal(t, "name", e.String(), "too_short")
	equal(t, "documentation", e.Documentation(), "input is too short")

	_, e = ParseDate("-", DateConfig{})
	equal(t, "dash", e, TooShort)

	for e := TooShort; e <= TimeTooLarge; e++ {
		if e.String() == "" || e.Documentation() == "" {
			t.Errorf("error %d has no text", e)
		}
	}
	equal(t, "unknown name", ParseError(255).String(), "")
	equal(t, "unknown documentation", ParseError(255).Documentation(), "")
}

func TestDateFromTimestampExtremes(t *testing.T) {
	for _, tt := range []struct {
		ts   int64
		want string
		err  ParseError
	}{
		{math.MinInt64, "", DateTooSmall},
		{math.MaxInt64, "", DateTooLarge},
		{-62_167_219_200_000, "0000-01-01", NoError},
		{-62_167_219_200_001, "", DateTooSmall},
		{253_402_300_799_000, "9999-12-31", NoError},
		{253_402_300_800_000, "", DateTooLarge},
		// special dates; the second shows the rounding down
		{-11_676_096_000 + 1000, "1600-01-01", NoError},
		{-11_676_096_000 + 86399, "1600-01-01", NoError},
		{-11_673_417_600, "1600-02-01", NoError},
		// the watershed
		{20_000_000_000, "2603-10-11", NoError},
		{20_000_000_001, "1970-08-20", NoError},
		{-20_000_000_000, "1336-03-23", NoError},
		{-20_000_000_001, "1969-05-14", NoError},
		// milliseconds
		{1_654_472_524, "2022-06-05", NoError},
		{1_654_472_524_000, "2022-06-05", NoError},
	} {
		d, e := DateFromTimestamp(tt.ts, false, DateConfig{})
		got := ""
		if e == NoError {
			got = d.String()
		}
		if got != tt.want || e != tt.err {
			t.Errorf("%d: got %q %v, want %q %v", tt.ts, got, e, tt.want, tt.err)
		}
	}
	equal(t, "ms", mustDate("2022-06-07").TimestampMs(), 1_654_560_000_000)
}

func dateOf(t time.Time) Date { return Date{uint16(t.Year()), uint8(t.Month()), uint8(t.Day())} }

func dateTimeOf(t time.Time) DateTime {
	return DateTime{dateOf(t), Time{Hour: uint8(t.Hour()), Minute: uint8(t.Minute()), Second: uint8(t.Second()), Microsecond: uint32(t.Nanosecond() / 1000)}}
}

func TestDateFromTimestampRange(t *testing.T) {
	try := func(ts int64, checkTimestamp bool) {
		d, e := DateFromTimestamp(ts, false, DateConfig{})
		if want := dateOf(time.Unix(ts, 0).UTC()); d != want || e != NoError {
			t.Fatalf("%d: got %v %v, want %v", ts, d, e, want)
		}
		if checkTimestamp && d.Timestamp() != ts {
			t.Fatalf("%v: timestamp %d, want %d", d, d.Timestamp(), ts)
		}
	}
	for ts := int64(0); ts < 4_000_000_000; ts += 86_400 {
		try(ts, true)
		try(ts+40_000, false)
		try(-ts, true)
		try(-ts-40_000, false)
	}
	// every day of the calendar, which the crate's test leaves out
	for ts := int64(unix0000); ts <= unix9999; ts += 86_400 {
		d, r, e := dateFromTimestampCalc(ts + 86_399)
		if want := dateOf(time.Unix(ts, 0).UTC()); d != want || r != 86_399 || e != NoError || d.Timestamp() != ts {
			t.Fatalf("%d: got %v %d %v, want %v", ts, d, r, e, want)
		}
		if p, e := ParseDate(d.String(), DateConfig{}); p != d || e != NoError {
			t.Fatalf("%v: parsed as %v %v", d, p, e)
		}
	}
}

func TestDateComparison(t *testing.T) {
	ordered(t, mustDate("2020-02-03"), mustDate("2021-01-02"))
	ordered(t, mustDate("2020-02-03"), mustDate("2020-03-02"))
	ordered(t, mustDate("2020-02-03"), mustDate("2020-02-04"))
}

func TestDateTimestampExact(t *testing.T) {
	for _, ts := range []int64{1_654_560_000, 1_654_560_000_000} {
		d, e := DateFromTimestamp(ts, true, DateConfig{})
		equal(t, ts, e, NoError)
		equal(t, ts, d.String(), "2022-06-07")
		equal(t, ts, d.Timestamp(), 1_654_560_000)
		_, e = DateFromTimestamp(ts+1, true, DateConfig{})
		equal(t, ts+1, e, DateNotExact)
	}
}

func TestDateFromTimestampDays(t *testing.T) {
	for _, d := range []Date{
		{1970, 1, 1}, {1970, 1, 31}, {1970, 2, 1}, {1970, 2, 28}, {1970, 3, 1}, {1600, 1, 1}, {1601, 1, 1}, {1700, 1, 1}, {1842, 8, 20},
		{1900, 1, 1}, {1900, 6, 1}, {1901, 1, 1}, {1904, 1, 1}, {1904, 2, 29}, {1904, 6, 1}, {1924, 6, 1}, {2200, 1, 1},
	} {
		ts := time.Date(int(d.Year), time.Month(d.Month), int(d.Day), 0, 0, 0, 0, time.UTC).Unix()
		got, e := DateFromTimestamp(ts, false, DateConfig{})
		equal(t, ts, e, NoError)
		equal(t, ts, got, d)
	}
}

func TestToday(t *testing.T) {
	for offset := int32(-86399); offset < 86399; offset += 1000 {
		before := time.Now()
		today, e := Today(offset)
		zone := time.FixedZone("", int(offset))
		if a, b := dateOf(before.In(zone)), dateOf(time.Now().In(zone)); e != NoError || today != a && today != b {
			t.Errorf("%d: got %v %v, want %v", offset, today, e, a)
		}
	}
	_, e := Today(86400)
	equal(t, "offset", e, OutOfRangeTz)
}

func TestTimeFromTimestamp(t *testing.T) {
	for _, tt := range []struct {
		second, microsecond uint32
		want                Time
		err                 ParseError
	}{
		{0, 0, Time{}, NoError},
		{1, 0, Time{Second: 1}, NoError},
		{3600, 0, Time{Hour: 1}, NoError},
		{3700, 0, Time{Hour: 1, Minute: 1, Second: 40}, NoError},
		{86399, 0, Time{Hour: 23, Minute: 59, Second: 59}, NoError},
		{0, 100, Time{Microsecond: 100}, NoError},
		{0, 5_000_000, Time{Second: 5}, NoError},
		{36_005, 1_500_000, Time{Hour: 10, Second: 6, Microsecond: 500_000}, NoError},
		{86400, 0, Time{}, TimeTooLarge},
		{86390, 10_000_000, Time{}, TimeTooLarge},
		{math.MaxUint32, math.MaxUint32, Time{}, TimeTooLarge},
	} {
		got, e := TimeFromTimestamp(tt.second, tt.microsecond, TimeConfig{})
		if got != tt.want || e != tt.err {
			t.Errorf("%d %d: got %v %v, want %v %v", tt.second, tt.microsecond, got, e, tt.want, tt.err)
		}
	}
	got := must(TimeFromTimestamp(1, 2, TimeConfig{UnixTimestampOffset: Offset(0)}))
	equal(t, "UTC", got.String(), "00:00:01.000002Z")
	got = must(TimeFromTimestamp(1, 2, TimeConfig{}))
	equal(t, "naive", got.String(), "00:00:01.000002")
}

func TestDateTimeFromTimestamp(t *testing.T) {
	try := func(want time.Time) {
		t.Helper()
		ts := want.Unix()
		dt, e := DateTimeFromTimestamp(ts, uint32(want.Nanosecond()/1000), DateTimeConfig{})
		if dt != dateTimeOf(want) || e != NoError || dt.Timestamp() != ts {
			t.Fatalf("%d: got %v %v (%d), want %v", ts, dt, e, dt.Timestamp(), want)
		}
	}
	try(time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC))
	try(time.Date(1970, 1, 1, 0, 0, 1, 0, time.UTC))
	try(time.Date(1970, 1, 1, 0, 1, 0, 0, time.UTC))
	try(time.Date(1970, 1, 2, 0, 0, 0, 0, time.UTC))
	try(time.Date(1970, 1, 2, 0, 0, 0, 500_000_000, time.UTC))
	try(time.Date(1969, 12, 30, 15, 51, 29, 10_630_000, time.UTC))
	for ts := int64(0); ts < 157_766_400; ts += 757 {
		try(time.Unix(ts, 0).UTC())
		try(time.Unix(-ts, 0).UTC())
	}
}

func TestDateTimeFromTimestampSpecific(t *testing.T) {
	for _, tt := range []struct {
		ts          int64
		microsecond uint32
		want        string
	}{
		{-11676095999, 4291493, "1600-01-01T00:00:05.291493"},
		{-1, 1667444, "1970-01-01T00:00:00.667444"},
		{32_503_680_000_000, 0, "3000-01-01T00:00:00"},
		{-11_676_096_000, 0, "1600-01-01T00:00:00"},
		{1_095_216_660_480, 3221223, "2004-09-15T02:51:03.701223"},
		{253_402_300_799_000, 999999, "9999-12-31T23:59:59.999999"},
		// the watershed
		{20_000_000_000, 0, "2603-10-11T11:33:20"},
		{20_000_000_001, 0, "1970-08-20T11:33:20.001000"},
		{-20_000_000_001, 0, "1969-05-14T12:26:39.999000"},
		{-20_000_000_000, 0, "1336-03-23T12:26:40"},
		{1_000_000_000, 999_999, "2001-09-09T01:46:40.999999"},
		{1_000_000_000_000, 999_999, "2001-09-09T01:46:40.999999"},
	} {
		dt, e := DateTimeFromTimestamp(tt.ts, tt.microsecond, DateTimeConfig{})
		equal(t, tt.ts, e, NoError)
		equal(t, tt.ts, dt.String(), tt.want)
	}
	_, e := DateTimeFromTimestamp(253_402_300_799_000, 1_000_000, DateTimeConfig{})
	equal(t, "large", e, DateTooLarge)
	_, e = DateTimeFromTimestamp(math.MaxInt64, 1_000_000, DateTimeConfig{TimestampUnit: Second})
	equal(t, "overflow of the seconds", e, TimeTooLarge)
	_, e = DateTimeFromTimestamp(1, math.MaxUint32, DateTimeConfig{TimestampUnit: Millisecond})
	equal(t, "overflow of the microseconds", e, TimeTooLarge)
	_, e = DateTimeFromTimestamp(math.MinInt64, 0, DateTimeConfig{})
	equal(t, "smallest", e, DateTooSmall)
}

func TestNow(t *testing.T) {
	near := func(got, want int64) {
		t.Helper()
		if got < want-1 || got > want+1 {
			t.Errorf("got %d, want %d", got, want)
		}
	}
	near(must(Now(0)).Timestamp(), time.Now().Unix())
	near(must(Now(3600)).Timestamp(), time.Now().Unix()+3600)
	near(must(Now(3600)).TimestampTz(), time.Now().Unix())
	_, e := NowAt(-1, 0, 0)
	equal(t, "before 1970", e, SystemTimeError)
}

func TestDateTimeWithTzOffset(t *testing.T) {
	z := mustDateTime("2022-01-01T12:13:14.567+00:00")
	equal(t, "-8", must(z.WithTimezoneOffset(Offset(-8*3600))).String(), "2022-01-01T12:13:14.567000-08:00")
	equal(t, "none", must(z.WithTimezoneOffset(TzOffset{})).String(), "2022-01-01T12:13:14.567000")
	naive := mustDateTime("2000-01-01T00:00:00")
	equal(t, "+16", must(naive.WithTimezoneOffset(Offset(16*3600))).String(), "2000-01-01T00:00:00+16:00")
	for _, seconds := range []int32{86_400, -86_400, math.MaxInt32, math.MinInt32 + 1} {
		_, e := naive.WithTimezoneOffset(Offset(seconds))
		equal(t, seconds, e, OutOfRangeTz)
	}
}

func TestDateTimeInTimezone(t *testing.T) {
	z := mustDateTime("2000-01-01T15:00:00.567000Z")
	equal(t, "+1", must(z.InTimezone(3_600)).String(), "2000-01-01T16:00:00.567000+01:00")
	equal(t, "-2", must(z.InTimezone(-7_200)).String(), "2000-01-01T13:00:00.567000-02:00")
	_, e := mustDateTime("2000-01-01T00:00:00").InTimezone(3_600)
	equal(t, "naive", e, TzRequired)
	_, e = z.InTimezone(86_400)
	equal(t, "range", e, OutOfRangeTz)
}

func TestTime(t *testing.T) {
	v := mustTime("12:13:14.123456")
	equal(t, "time", v, Time{Hour: 12, Minute: 13, Second: 14, Microsecond: 123456})
	equal(t, "time", v.String(), "12:13:14.123456")
}

func TestTimeComparison(t *testing.T) {
	ordered(t, mustTime("12:10:20"), mustTime("12:13:14"))
	ordered(t, mustTime("12:13:13.999"), mustTime("12:13:14.123"))
	ordered(t, mustTime("12:10:00+01:00"), mustTime("12:10:00+00:00"))
	ordered(t, mustTime("12:13:13.123+00:00"), mustTime("12:13:13.999+00:00"))
	ordered(t, mustTime("12:13:13+00:00"), mustTime("12:13:13-20:00"))
	ordered(t, mustTime("15:00:00+01:00"), mustTime("15:00:00-01:00"))
	if mustTime("12:10:00+00:00") == mustTime("12:10:00+01:00") || mustTime("12:13:14") == mustTime("12:10:20") {
		t.Error("different times are equal")
	}
}

func TestTimeTotals(t *testing.T) {
	v := mustTime("01:02:03.04")
	equal(t, "seconds", v.TotalSeconds(), 3600+2*60+3)
	equal(t, "ms", v.TotalMs(), (3600+2*60+3)*1000+40)
	v = mustTime("12:13:14.999999")
	equal(t, "seconds", v.TotalSeconds(), 12*3600+13*60+14)
	equal(t, "ms", v.TotalMs(), (12*3600+13*60+14)*1000+999)
}

func TestTimeWithTzOffset(t *testing.T) {
	z := mustTime("12:13:14.567+00:00")
	equal(t, "-8", must(z.WithTimezoneOffset(Offset(-8*3600))).String(), "12:13:14.567000-08:00")
	equal(t, "none", must(z.WithTimezoneOffset(TzOffset{})).String(), "12:13:14.567000")
	naive := mustTime("00:00:00")
	equal(t, "+16", must(naive.WithTimezoneOffset(Offset(16*3600))).String(), "00:00:00+16:00")
	_, e := naive.WithTimezoneOffset(Offset(86_400))
	equal(t, "range", e, OutOfRangeTz)
}

func TestTimeInTimezone(t *testing.T) {
	z := mustTime("15:00:00.567Z")
	equal(t, "+1", must(z.InTimezone(3_600)).String(), "16:00:00.567000+01:00")
	equal(t, "-2", must(z.InTimezone(-7_200)).String(), "13:00:00.567000-02:00")
	_, e := mustTime("10:00:00").InTimezone(3_600)
	equal(t, "naive", e, TzRequired)
	_, e = z.InTimezone(86_400)
	equal(t, "range", e, OutOfRangeTz)
	// the crate's arithmetic stops at midnight, and fails after it
	equal(t, "before midnight", must(mustTime("01:00:00Z").InTimezone(-7_200)).String(), "00:00:00-02:00")
	_, e = mustTime("23:00:00Z").InTimezone(7_200)
	equal(t, "after midnight", e, TimeTooLarge)
}

func TestDateTime(t *testing.T) {
	naive := Time{Hour: 12, Minute: 13, Second: 14, Microsecond: 123456}
	equal(t, "naive", mustDateTime("2020-01-01T12:13:14.123456"), DateTime{Date{2020, 1, 1}, naive})
	z := Time{Hour: 12, Minute: 13, Second: 14, TzOffset: Offset(0)}
	equal(t, "z", mustDateTime("2020-01-01 12:13:14z"), DateTime{Date{2020, 1, 1}, z})
	equal(t, "z", mustDateTime("2020-01-01 12:13:14z").String(), "2020-01-01T12:13:14Z")
	z.TzOffset = Offset(7_200)
	equal(t, "+2", mustDateTime("2020-01-01T12:13:14+02:00"), DateTime{Date{2020, 1, 1}, z})

	// U+2212 as the sign of a negative time zone
	for _, tt := range []struct {
		input   string
		seconds int32
		want    string
	}{
		{"2020-01-01T12:13:14−02:15", -8100, "2020-01-01T12:13:14-02:15"},
		{"2020-01-01T12:13:14−00:01", -60, "2020-01-01T12:13:14-00:01"},
		{"2020-01-01T12:13:14−01:00", -3600, "2020-01-01T12:13:14-01:00"},
	} {
		dt := mustDateTime(tt.input)
		equal(t, tt.input, dt.Time.TzOffset, Offset(tt.seconds))
		equal(t, tt.input, dt.String(), tt.want)
	}
}

func TestDateTimeTimestamp(t *testing.T) {
	for _, tt := range []struct {
		input             string
		ms, tzMs, seconds int64
	}{
		{"1970-01-02T00:00", 86_400_000, 86_400_000, 86_400},
		{"1970-01-02T00:00Z", 86_400_000, 86_400_000, 86_400},
		{"1970-01-02T00:00+01:00", 86_400_000, 82_800_000, 86_400},
		{"1970-01-02T00:00:00.123Z", 86_400_123, 86_400_123, 86_400},
		{"1970-01-02T00:00:00.123+01:00", 86_400_123, 82_800_123, 86_400},
		{"2022-06-07T00:00:01.111Z", 1_654_560_001_111, 1_654_560_001_111, 1_654_560_001},
		{"2022-06-07T00:00:01.111+02:00", 1_654_560_001_111, 1_654_552_801_111, 1_654_560_001},
	} {
		dt := mustDateTime(tt.input)
		equal(t, tt.input, dt.TimestampMs(), tt.ms)
		equal(t, tt.input, dt.TimestampTzMs(), tt.tzMs)
		equal(t, tt.input, dt.Timestamp(), tt.seconds)
		equal(t, tt.input, dt.TimestampTz(), tt.tzMs/1000)
	}
}

func TestDateTimeComparison(t *testing.T) {
	ordered(t, mustDateTime("2020-02-03T04:05:06.07"), mustDateTime("2021-01-02T03:04:05.06"))
	ordered(t, mustDateTime("2020-02-03T04:05:06.123"), mustDateTime("2020-02-03T04:05:06.124"))
	ordered(t, mustDateTime("2000-01-01T00:00:00+02:00"), mustDateTime("2000-01-01T00:00:00+01:00"))
	// a naive datetime has the other's time zone
	equal(t, "naive", mustDateTime("2000-01-01T00:00:00+01:00").Compare(mustDateTime("2000-01-01T00:00:00")), 0)
	ordered(t, mustDateTime("2000-01-01T15:00:00Z"), mustDateTime("2000-01-01T15:30:00"))
	ordered(t, mustDateTime("2000-01-01T15:30:00"), mustDateTime("2000-01-01T16:00:00+01:00"))
	ordered(t, mustDateTime("1970-01-01T04:00:00.222+02:00"), mustDateTime("1970-01-01T03:00:00Z"))
	// the microseconds count
	ordered(t, mustDateTime("1970-01-01T04:00:00.222+02:00"), mustDateTime("1970-01-01T04:00:00.333+02:00"))
	// the time zone counts also on different dates
	ordered(t, mustDateTime("2022-01-02T01:00:00+03:00"), mustDateTime("2022-01-01T23:00:00Z"))
	// one moment in two time zones: neither less nor ==
	a, b := mustDateTime("2000-01-01T15:00:00Z"), mustDateTime("2000-01-01T16:00:00+01:00")
	equal(t, "moment", a.Compare(b), 0)
	if a == b {
		t.Error("datetimes of different time zones are ==")
	}
}

func lines(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var r []string
	for _, line := range strings.Split(string(b), "\n") {
		if line = strings.TrimRight(line, "\r"); line != "" && line[0] != '#' {
			r = append(r, line)
		}
	}
	return r
}

func TestOkValues(t *testing.T) {
	types := map[string]string{"date": "Date", "time": "Time", "dt": "DateTime"}
	for _, line := range lines(t, "values_ok.txt") {
		prefix, rest, _ := strings.Cut(line, ":")
		input, want, ok := strings.Cut(rest, "->")
		if !ok || types[prefix] == "" {
			t.Fatalf("unexpected line: %q", line)
		}
		v, e := parse(types[prefix], strings.TrimSpace(input))
		if e != NoError || v.String() != strings.TrimSpace(want) {
			t.Errorf("%q: got %v %v", line, v, e)
		}
	}
}

func TestErrValues(t *testing.T) {
	for _, line := range lines(t, "values_err.txt") {
		if dt, e := ParseDateTimeRFC3339(strings.TrimSpace(line), TimeConfig{}); e == NoError {
			t.Errorf("unexpected valid line: %q: %v", line, dt)
		}
	}
}

func TestDuration(t *testing.T) {
	for _, tt := range []struct {
		input        string
		want         Duration
		text         string
		seconds      int64
		microseconds int32
		ms           int64
	}{
		{"P1Y", Duration{true, 365, 0, 0}, "P1Y", 365 * 86_400, 0, 365 * 86_400_000},
		{"PT0S", Duration{true, 0, 0, 0}, "PT0S", 0, 0, 0},
		{"P1MT1.5S", Duration{true, 30, 1, 500_000}, "P30DT1.5S", 30*86_400 + 1, 500_000, 30*86_400_000 + 1500},
		{"P1DT0.5S", Duration{true, 1, 0, 500_000}, "P1DT0.5S", 86_400, 500_000, 86_400_500},
		{"-PT1.001S", Duration{false, 0, 1, 1_000}, "-PT1.001S", -1, -1_000, -1_001},
		{"-P1DT42.123456S", Duration{false, 1, 42, 123_456}, "-P1DT42.123456S", -86_442, -123_456, -86_442_123},
		{"P1.123W", Duration{true, 7, 74390, 400_000}, "P7DT20H39M50.4S", 7*86_400 + 74390, 400_000, 679_190_400},
		{"PT5H45M", Duration{true, 0, 20700, 0}, "PT5H45M", 5*60*60 + 45*60, 0, 20_700_000},
		{"PT30M", Duration{true, 0, 1800, 0}, "PT30M", 30 * 60, 0, 1_800_000},
		{"P1YT2.1S", Duration{true, 365, 2, 100_000}, "P1YT2.1S", 365*86_400 + 2, 100_000, 365*86_400_000 + 2100},
		{"999999999 day 00:00", Duration{true, 999_999_999, 0, 0}, "P2739726Y9D", 86_399_999_913_600, 0, 86_399_999_913_600_000},
	} {
		d, e := ParseDuration(tt.input, TimeConfig{})
		equal(t, tt.input, e, NoError)
		equal(t, tt.input, d, tt.want)
		equal(t, tt.input, d.String(), tt.text)
		equal(t, tt.input, d.SignedTotalSeconds(), tt.seconds)
		equal(t, tt.input, d.SignedMicroseconds(), tt.microseconds)
		equal(t, tt.input, d.SignedTotalMs(), tt.ms)
	}
	_, e := ParseDuration("184467440737095516151 day 00:00", TimeConfig{})
	equal(t, "large", e, DurationValueTooLarge)
}

func TestNewDuration(t *testing.T) {
	for _, tt := range []struct {
		positive                 bool
		day, second, microsecond uint32
		want                     Duration
		text                     string
		err                      ParseError
	}{
		{false, 1, 86500, 1_000_123, Duration{false, 2, 101, 123}, "-P2DT1M41.000123S", NoError},
		{true, 0, 0, 1_000_000, Duration{true, 0, 1, 0}, "PT1S", NoError},
		{true, math.MaxUint32, math.MaxUint32, 905969663, Duration{}, "", DurationValueTooLarge},
		{true, math.MaxUint32, 0, 0, Duration{}, "", DurationDaysTooLarge},
		{true, 999_999_999, 86399, 999_999, Duration{true, 999_999_999, 86399, 999_999}, "P2739726Y9DT23H59M59.999999S", NoError},
		{true, 999_999_999, 86399, 1_000_000, Duration{}, "", DurationDaysTooLarge},
		{false, 999_999_999, 86399, 999_999, Duration{false, 999_999_999, 86399, 999_999}, "-P2739726Y9DT23H59M59.999999S", NoError},
		{false, 999_999_999, 86399, 1_000_000, Duration{}, "", DurationDaysTooLarge},
	} {
		d, e := NewDuration(tt.positive, tt.day, tt.second, tt.microsecond)
		equal(t, tt.text, e, tt.err)
		equal(t, tt.text, d, tt.want)
		if e == NoError {
			equal(t, tt.text, d.String(), tt.text)
		}
	}
}

func TestDurationComparison(t *testing.T) {
	ordered(t, must(NewDuration(true, 0, 0, 1_000_000)), must(NewDuration(true, 0, 0, 1_000_001)))
	ordered(t, Duration{false, 4, 0, 0}, Duration{true, 3, 0, 0})
	ordered(t, Duration{false, 4, 0, 0}, Duration{false, 3, 0, 0})
	ordered(t, mustDuration("-P2D"), mustDuration("+P1D"))
	ordered(t, mustDuration("P3DT4H5M6.7S"), mustDuration("P4DT1H"))
}

func TestParseInt(t *testing.T) {
	for s, want := range map[string]int64{
		"0": 0, "1": 1, "123": 123, "-123": -123, "+123": 123, "1585201087123789": 1585201087123789,
		"-09223372036854775808": math.MinInt64, "9223372036854775807": math.MaxInt64,
	} {
		if v, ok := ParseInt(s); !ok || v != want {
			t.Errorf("%q: got %d %v", s, v, ok)
		}
	}
	for _, s := range []string{
		"xxx", "--1", "", "92233720368547758089", "-92233720368547758089", "18446744073709551616", "18446745728355951616",
		"20000000000000000000", "-", "+", "9223372036854775808", "-9223372036854775809", "1_0", " 1", "1 ",
	} {
		if v, ok := ParseInt(s); ok {
			t.Errorf("%q: got %d", s, v)
		}
	}
}

func TestParseIntFloat(t *testing.T) {
	for s, want := range map[string]string{
		"0": "Int(0)", "1": "Int(1)", "-1": "Int(-1)", "1.": "Float(1)", "1.5": "Float(1.5)", "-1.5": "Float(-1.5)", "1.0": "Float(1)",
		"1585201087123789": "Int(1585201087123789)", "1111111111111111": "Int(1111111111111111)", "111111111.11111": "Float(1.1111111111111e+08)",
		"1111111111111111111111111111.11111": "Float(1.111111111111111e+27)",
		// not in the crate's tests, but in its float syntax
		".5": "Float(0.5)", "+.5": "Float(0.5)", "1.e3": "Float(1000)", "1.5E-1": "Float(0.15)", "1.0e999": "Float(+Inf)", "-1.0e999": "Float(-Inf)", "1.0e-999": "Float(0)",
		"xxx": "Err", "--1": "Err", "123.XX": "Err", "": "Err", "9223372036854775809": "Err", "092233720368547758089": "Err",
		"-092233720368547758089": "Err", "9223372036854775808": "Err", "123.12 ": "Err", "-": "Err", "+": "Err",
		".": "Err", "-.": "Err", "1.5e": "Err", "1.5e+": "Err", "1e3": "Err", "1_0.5": "Err", "0x1.8p1": "Err", "nan": "Err", "inf": "Err", "1.2.3": "Err", ".e3": "Err",
	} {
		kind, i, f := ParseIntFloat(s)
		got := "Err"
		if kind == IntNumber {
			got = fmt.Sprintf("Int(%d)", i)
		} else if kind == FloatNumber {
			got = fmt.Sprintf("Float(%s)", strconv.FormatFloat(f, 'g', -1, 64))
		}
		equal(t, strconv.Quote(s), got, want)
	}
}

func TestTruncateSeconds(t *testing.T) {
	config := TimeConfig{MicrosecondsPrecisionOverflowBehavior: Truncate}
	equal(t, "time", must(ParseTime("12:13:12.123456789", config)).String(), "12:13:12.123456")
	equal(t, "datetime", must(ParseDateTime("2020-01-01T12:13:12.123456789", DateTimeConfig{TimeConfig: config})).String(), "2020-01-01T12:13:12.123456")
	equal(t, "duration", must(ParseDuration("00:00:00.1234567", config)).String(), "PT0.123456S")
}

func TestUnixTimestampOffset(t *testing.T) {
	// RFC 3339 texts do not get it
	config := TimeConfig{UnixTimestampOffset: Offset(0)}
	equal(t, "time", must(ParseTime("12:13:12", config)).String(), "12:13:12")
	equal(t, "datetime", must(ParseDateTime("2020-01-01T12:13:12", DateTimeConfig{TimeConfig: config})).String(), "2020-01-01T12:13:12")
	// timestamps do
	config.MicrosecondsPrecisionOverflowBehavior = Truncate
	equal(t, "UTC", must(ParseDateTime("1689102037.5586429", DateTimeConfig{TimeConfig: config})).String(), "2023-07-11T19:00:37.558643Z")
	config.UnixTimestampOffset = TzOffset{}
	equal(t, "naive", must(ParseDateTime("1689102037.5586429", DateTimeConfig{TimeConfig: config})).String(), "2023-07-11T19:00:37.558643")
}

func TestConfigDefaults(t *testing.T) {
	equal(t, "time", TimeConfig{}, TimeConfig{Error, TzOffset{}})
	equal(t, "date", DateConfig{}, DateConfig{Infer})
	equal(t, "datetime", DateTimeConfig{}, DateTimeConfig{Infer, TimeConfig{Error, TzOffset{}}})
}

func TestConfigFromString(t *testing.T) {
	for s, want := range map[string]TimestampUnit{"s": Second, "ms": Millisecond, "infer": Infer, "S": Second, "Infer": Infer} {
		if got, ok := ParseTimestampUnit(s); !ok || got != want {
			t.Errorf("%q: got %v %v", s, got, ok)
		}
	}
	for s, want := range map[string]MicrosecondsPrecisionOverflowBehavior{"truncate": Truncate, "error": Error, "TRUNCATE": Truncate} {
		if got, ok := ParseMicrosecondsPrecisionOverflowBehavior(s); !ok || got != want {
			t.Errorf("%q: got %v %v", s, got, ok)
		}
	}
	for _, s := range []string{"invalid", "", "\u017f", "m\u017f"} {
		if _, ok := ParseTimestampUnit(s); ok {
			t.Errorf("%q is a timestamp unit", s)
		}
		if _, ok := ParseMicrosecondsPrecisionOverflowBehavior(s); ok {
			t.Errorf("%q is a behaviour", s)
		}
	}
}

func TestTimestampUnits(t *testing.T) {
	equal(t, "s", must(ParseDate("1640995200", DateConfig{Second})).String(), "2022-01-01")
	equal(t, "ms", must(ParseDate("1640995200000", DateConfig{Millisecond})).String(), "2022-01-01")
	equal(t, "-1 ms", must(DateFromTimestamp(-1, false, DateConfig{Millisecond})).String(), "1969-12-31")
	equal(t, "s", must(ParseDateTime("1641039194", DateTimeConfig{TimestampUnit: Second})).String(), "2022-01-01T12:13:14")
	equal(t, "ms", must(ParseDateTime("1641039194000", DateTimeConfig{TimestampUnit: Millisecond})).String(), "2022-01-01T12:13:14")
	equal(t, "-1 ms", must(DateTimeFromTimestamp(-1, 0, DateTimeConfig{TimestampUnit: Millisecond})).String(), "1969-12-31T23:59:59.999000")
}

func TestDateTimeFromFloat(t *testing.T) {
	for _, tt := range []struct {
		unit      TimestampUnit
		timestamp float64
		want      string
	}{
		{Second, 0.125, "1970-01-01T00:00:00.125000"},
		{Second, -0.125, "1969-12-31T23:59:59.875000"},
		{Second, -0.5, "1969-12-31T23:59:59.500000"},
		{Second, -1.0, "1969-12-31T23:59:59"},
		{Second, -1.125, "1969-12-31T23:59:58.875000"},
		{Second, -1_654_619_320.25, "1917-07-27T07:31:19.750000"},
		// rounds up to the next whole second
		{Second, -0.0000004, "1970-01-01T00:00:00"},
		{Millisecond, 125.5, "1970-01-01T00:00:00.125500"},
		{Millisecond, -125.5, "1969-12-31T23:59:59.874500"},
		{Millisecond, -0.25, "1969-12-31T23:59:59.999750"},
		{Infer, -0.125, "1969-12-31T23:59:59.875000"},
		{Infer, -1.125, "1969-12-31T23:59:58.875000"},
		// read as milliseconds
		{Infer, -20_000_000_000.25, "1969-05-14T12:26:39.999750"},
		{Infer, 1_654_619_320.000123, "2022-06-07T16:28:40.000123"},
		{Infer, 1_654_619_320_123.123, "2022-06-07T16:28:40.123123"},
	} {
		dt, e := DateTimeFromFloat(tt.timestamp, DateTimeConfig{TimestampUnit: tt.unit})
		equal(t, tt.timestamp, e, NoError)
		equal(t, tt.timestamp, dt.String(), tt.want)
	}
	_, e := DateTimeFromFloat(math.Inf(1), DateTimeConfig{})
	equal(t, "inf", e, DateTooLarge)
	_, e = DateTimeFromFloat(math.Inf(-1), DateTimeConfig{TimestampUnit: Second})
	equal(t, "-inf", e, DateTooSmall)

	for _, s := range []string{"-0.125", "-0.875", "-1.125", "-59.999999", "-1654619320.000123", "-20000000000.25"} {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			t.Fatal(err)
		}
		equal(t, s, must(DateTimeFromFloat(f, DateTimeConfig{})), mustDateTime(s))
	}
}

func TestDateTimeFloatText(t *testing.T) {
	for _, tt := range []struct {
		unit        TimestampUnit
		input, want string
		err         ParseError
	}{
		{Millisecond, "125.5", "1970-01-01T00:00:00.125500", NoError},
		{Millisecond, "-125.5", "1969-12-31T23:59:59.874500", NoError},
		{Millisecond, "30000000000000.5", "2920-08-30T05:20:00.000500", NoError},
		// above the watershed, but the unit is seconds
		{Second, "20000000001.5", "2603-10-11T11:33:21.500000", NoError},
		// read as milliseconds, and not again after that
		{Infer, "30000000000000.5", "2920-08-30T05:20:00.000500", NoError},
		// milliseconds, although the integer part alone is not above the watershed
		{Infer, "20000000000.5", "1970-08-20T11:33:20.000500", NoError},
		{Second, "20000000001.123", "2603-10-11T11:33:21.123001", NoError},
		{Millisecond, "125.1234", "", MillisecondFractionTooLong},
		{Second, "20000000001.1234567", "", SecondFractionTooLong},
		{Infer, "20000000001.1234", "", MillisecondFractionTooLong},
		{Infer, "125.1234567", "", SecondFractionTooLong},
	} {
		dt, e := ParseDateTime(tt.input, DateTimeConfig{TimestampUnit: tt.unit})
		equal(t, tt.input, e, tt.err)
		if e == NoError && tt.err == NoError {
			equal(t, tt.input, dt.String(), tt.want)
		}
	}
}

func TestNoAllocations(t *testing.T) {
	for name, f := range map[string]func() ParseError{
		"date": func() ParseError { _, e := ParseDate("2020-01-01", DateConfig{}); return e },
		"time": func() ParseError { _, e := ParseTime("12:13:14.123456Z", TimeConfig{}); return e },
		"datetime": func() ParseError {
			_, e := ParseDateTime("2020-01-01T12:13:14.123456+02:00", DateTimeConfig{})
			return e
		},
		"timestamp":     func() ParseError { _, e := ParseDateTime("1654646404.123456", DateTimeConfig{}); return e },
		"duration":      func() ParseError { _, e := ParseDuration("P1DT42.5S", TimeConfig{}); return e },
		"duration days": func() ParseError { _, e := ParseDuration("1 day, 01:02:03.123456", TimeConfig{}); return e },
	} {
		if n := testing.AllocsPerRun(100, func() {
			if e := f(); e != NoError {
				t.Error(name, e)
			}
		}); n != 0 {
			t.Errorf("%s: %v allocations", name, n)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, tests := range [][]paramTest{paramDateTests, paramTimeTests, paramDateTimeTests, paramDurationTests} {
		for _, tt := range tests {
			f.Add(tt.input)
		}
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, b := range []MicrosecondsPrecisionOverflowBehavior{Error, Truncate} {
			config := TimeConfig{MicrosecondsPrecisionOverflowBehavior: b}
			// what is printed is read again as the same value
			if v, e := ParseTime(s, config); e == NoError && mustTime(v.String()) != v {
				t.Errorf("%q: %v", s, v)
			}
			if v, e := ParseDuration(s, config); e == NoError && mustDuration(v.String()) != v {
				t.Errorf("%q: %v", s, v)
			}
			for _, unit := range []TimestampUnit{Infer, Second, Millisecond} {
				if v, e := ParseDate(s, DateConfig{unit}); e == NoError && mustDate(v.String()) != v {
					t.Errorf("%q: %v", s, v)
				}
				if v, e := ParseDateTime(s, DateTimeConfig{unit, config}); e == NoError && mustDateTime(v.String()) != v {
					t.Errorf("%q: %v", s, v)
				}
			}
		}
	})
}

// TestSmallestOffset: the crate checks an offset with abs(), and the abs() of
// the smallest i32 is negative in a release build.
func TestSmallestOffset(t *testing.T) {
	now, e := NowAt(1_600_000_000, 0, math.MinInt32)
	if e != NoError {
		t.Fatal(e)
	}
	if want := (Date{Year: 1952, Month: 8, Day: 26}); now.Date != want {
		t.Errorf("got %v, want %v", now.Date, want)
	}
	for _, offset := range []int32{math.MinInt32 + 1, -86400, 86400, math.MaxInt32} {
		if _, e := NowAt(1_600_000_000, 0, offset); e != OutOfRangeTz {
			t.Errorf("offset %d: %v", offset, e)
		}
	}
}
