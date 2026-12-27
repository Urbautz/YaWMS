package yawmstest

import (
	_ "embed"
	"html/template"
	"os"
	"time"
)

//go:embed report.html.tmpl
var reportHTML string

var reportTmpl = template.Must(template.New("report").Funcs(template.FuncMap{
	"dur":  fmtDuration,
	"time": func(t time.Time) string { return t.Format("2006-01-02 15:04:05") },
	"checksOK": func(s *StepResult) int {
		n := 0
		for _, c := range s.Checks {
			if c.OK {
				n++
			}
		}
		return n
	},
	"share": func(part, whole time.Duration) float64 {
		if whole <= 0 {
			return 0
		}
		return 100 * float64(part) / float64(whole)
	},
}).Parse(reportHTML))

// writeReport writes the report as a self-contained HTML page.
func writeReport(rep *Report, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := reportTmpl.Execute(f, rep); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
