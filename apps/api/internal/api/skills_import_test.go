package api

import "testing"

func TestParseSkillMd(t *testing.T) {
	cases := []struct {
		in, wantName, wantPrompt string
	}{
		{"# My Skill\nDo the thing well.", "My Skill", "# My Skill\nDo the thing well."},
		{"---\nname: Front Matter\n---\nBody here.", "Front Matter", "Body here."},
		{"just a body, no h1", "Imported Skill", "just a body, no h1"},
		{"---\ndescription: x\n---\n# H1 Wins\nbody", "H1 Wins", "# H1 Wins\nbody"},
	}
	for _, c := range cases {
		name, prompt := parseSkillMd(c.in)
		if name != c.wantName {
			t.Errorf("name(%q)=%q want %q", c.in, name, c.wantName)
		}
		if prompt != c.wantPrompt {
			t.Errorf("prompt(%q)=%q want %q", c.in, prompt, c.wantPrompt)
		}
	}
}

func TestValidSkillFetchURL(t *testing.T) {
	ok := []string{
		"https://raw.githubusercontent.com/o/r/main/SKILL.md",
		"https://gist.githubusercontent.com/o/id/raw/SKILL.md",
		"https://github.com/o/r/raw/main/SKILL.md",
	}
	bad := []string{
		"http://raw.githubusercontent.com/o/r/main/SKILL.md", // not https
		"https://github.com/o/r/blob/main/SKILL.md",          // not a /raw/ path
		"https://evil.com/raw/x",                             // wrong host
		"https://raw.githubusercontent.com.evil.com/x",       // suffix trick
		"file:///etc/passwd",
		"https://169.254.169.254/latest/meta-data/", // SSRF metadata
	}
	for _, u := range ok {
		if !validSkillFetchURL(u) {
			t.Errorf("expected allowed: %s", u)
		}
	}
	for _, u := range bad {
		if validSkillFetchURL(u) {
			t.Errorf("expected blocked: %s", u)
		}
	}
}
