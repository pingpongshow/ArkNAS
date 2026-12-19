package manage

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHealthFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".arknas", "history")
	f := healthFile(dir, "WDC WD80/EFAX x")
	if filepath.Base(f) != "WDC_WD80_EFAX_x.csv" || filepath.Base(filepath.Dir(f)) != "drives" {
		t.Fatal(f)
	}
	at := time.Unix(1800000000, 0).UTC()
	a := []HealthPoint{{Time: at, Celsius: 35, Hours: 100, Wear: -1, Spare: -1, Unsafe: -1}}
	b := []HealthPoint{{Time: at.Add(24 * time.Hour), Celsius: 36, Hours: 124, Replaced: 8, Wear: -1, Spare: -1, Unsafe: -1, Test: "extended passed"}}
	if err := appendHealth(f, a); err != nil {
		t.Fatal(err)
	}
	if err := appendHealth(f, b); err != nil {
		t.Fatal(err)
	}
	l, err := readHealth(f)
	if err != nil || len(l) != 2 || l[1].Replaced != 8 || l[1].Test != "extended passed" || !l[0].Time.Equal(at) || l[0].Wear != -1 {
		t.Fatalf("%+v %v", l, err)
	}
}

func TestJudgeHealth(t *testing.T) {
	now := time.Unix(1800000000, 0)
	day := func(n int) time.Time { return now.Add(time.Duration(n) * 24 * time.Hour) }
	p := func(n, c int, replaced, pending int64) HealthPoint {
		return HealthPoint{Time: day(n), Celsius: c, Replaced: replaced, Pending: pending, Wear: -1, Spare: -1, Unsafe: -1}
	}
	var good []HealthPoint
	for i := -40; i <= 0; i++ {
		good = append(good, p(i, 35, 0, 0))
	}
	if v, n := judgeHealth(good, 10); v != "good" || len(n) != 0 {
		t.Error(v, n)
	}
	worse := append(good[:len(good):len(good)], p(1, 35, 16, 0))
	if v, n := judgeHealth(worse, 10); v != "bad" || !strings.Contains(n[0], "grew from 0 to 16") {
		t.Error(v, n)
	}
	var warm []HealthPoint
	for i := -40; i <= 0; i++ {
		c := 34
		if i > -7 {
			c = 42
		}
		warm = append(warm, p(i, c, 0, 0))
	}
	if v, n := judgeHealth(warm, 10); v != "watch" || !strings.Contains(strings.Join(n, " "), "warmer") {
		t.Error(v, n)
	}
	ssd := []HealthPoint{{Time: now, Celsius: 40, Wear: 93, Spare: 8, Unsafe: 3}}
	if v, n := judgeHealth(ssd, 10); v != "bad" || len(n) != 2 {
		t.Error(v, n)
	}
	if v, _ := judgeHealth(nil, 10); v != "" {
		t.Error(v)
	}
}
