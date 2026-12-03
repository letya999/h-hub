package v1

import "slices"

type FormScreen struct {
	Step     string     `json:"step"`
	Template string     `json:"template"`
	Groups   [][]string `json:"groups,omitempty"`
}

func (f FormDefinition) StandardScreens(oauth bool) []FormScreen {
	var screens []FormScreen
	if oauth {
		screens = append(screens, FormScreen{Step: "provider", Template: "provider"})
		if slices.Contains(f.Methods, "device") {
			screens = append(screens, FormScreen{Step: "code", Template: "code"})
		}
	} else {
		screens = f.fieldScreens()
	}
	return append(screens, FormScreen{Step: "check", Template: "progress"})
}

func (f FormDefinition) fieldScreens() []FormScreen {
	var fields, files []string
	for _, field := range f.Fields {
		if field.Kind == "bytes" {
			files = append(files, field.ID)
		} else {
			fields = append(fields, field.ID)
		}
	}
	var screens []FormScreen
	if len(fields) != 0 {
		screens = append(screens, FormScreen{Step: "input", Template: "fields", Groups: [][]string{fields}})
	}
	if len(files) != 0 {
		screens = append(screens, FormScreen{Step: "file", Template: "file", Groups: [][]string{files}})
	}
	return screens
}

func (f FormDefinition) ValidScreens(oauth bool) bool {
	if len(f.Screens) == 0 {
		return true
	}
	expected := f.StandardScreens(oauth)
	if len(f.Screens) != len(expected) {
		return false
	}
	for i, screen := range f.Screens {
		want := expected[i]
		if screen.Step != want.Step || screen.Template != want.Template ||
			!slices.Equal(screenFields(screen.Groups), screenFields(want.Groups)) ||
			slices.ContainsFunc(screen.Groups, func(group []string) bool { return len(group) == 0 }) {
			return false
		}
	}
	return true
}

func screenFields(groups [][]string) []string {
	var ids []string
	for _, group := range groups {
		ids = append(ids, group...)
	}
	slices.Sort(ids)
	return ids
}
