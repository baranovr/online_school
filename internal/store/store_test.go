package store

import "testing"

func TestApplyUnlocks(t *testing.T) {
	cases := []struct {
		name string
		done []bool
		want []bool
	}{
		{"nothing done: only first open", []bool{false, false, false}, []bool{true, false, false}},
		{"first done: second opens", []bool{true, false, false}, []bool{true, true, false}},
		{"all done: all open", []bool{true, true, true}, []bool{true, true, true}},
		// Админ вставил новый урок #2 в пройденный курс: следующие уроки не закрываются.
		{"new lesson inserted", []bool{true, false, true, true, false}, []bool{true, true, true, true, true}},
		{"gap after done", []bool{true, true, false, false}, []bool{true, true, true, false}},
	}
	for _, c := range cases {
		lessons := make([]Lesson, len(c.done))
		for i, d := range c.done {
			lessons[i].Done = d
		}
		ApplyUnlocks(lessons)
		for i := range lessons {
			if lessons[i].Unlocked != c.want[i] {
				t.Errorf("%s: lesson %d unlocked=%v, want %v", c.name, i+1, lessons[i].Unlocked, c.want[i])
			}
			if lessons[i].Number != i+1 {
				t.Errorf("%s: lesson %d number=%d", c.name, i+1, lessons[i].Number)
			}
		}
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Sketching from Zero":     "sketching-from-zero",
		"  Abstract   Drawing! ":  "abstract-drawing",
		"Materials: Buying/Guide": "materials-buying-guide",
		"Курс":                    "",
		"Lesson 2.0":              "lesson-2-0",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSplitStatements(t *testing.T) {
	got := splitStatements("-- comment\nCREATE TABLE a (x INT);\r\n\r\nINSERT INTO a VALUES (1);\n-- trailing\n")
	if len(got) != 2 || got[0] != "-- comment\nCREATE TABLE a (x INT)" || got[1] != "INSERT INTO a VALUES (1)" {
		t.Fatalf("unexpected split: %q", got)
	}
}
