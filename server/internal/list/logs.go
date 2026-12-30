package list

import "github.com/Urbautz/YaWMS/server/internal/store"

// logsList is the transaction log (sys.logs, package translog), newest first.
// YaWMS writes it. The long texts are DetailOnly: they can be filtered by, but
// only the detail panel loads and shows them.
func logsList() *List {
	str := func(name, title string, maxLength int) Field {
		return Field{Name: name, Title: title, Type: TypeString, MaxLength: maxLength}
	}
	text := func(name, title string) Field {
		return Field{Name: name, Title: title, Type: TypeText, Hidden: true, DetailOnly: true, Mono: true}
	}
	return &List{
		ID:         store.CollLogs,
		Collection: store.CollLogs,
		Title:      "Logs",
		Key:        "requestId",
		Label:      "action",
		ReadOnly:   true,
		NoNotes:    true, // it is deleted before long
		Fields: readOnly([]Field{
			{Name: "at", Title: "Time", Type: TypeDateTime},
			{Name: "result", Title: "Result", Type: TypeChoice, Options: []store.StatusValue{
				{Value: store.LogOK, Title: "OK"}, {Value: store.LogError, Title: "Error"}}},
			{Name: "kind", Title: "Kind", Type: TypeChoice, Options: []store.StatusValue{
				{Value: store.LogRequest, Title: "Request"}, {Value: store.LogJob, Title: "Job"}}},
			str("action", "Action", 1000),
			{Name: "status", Title: "Status", Type: TypeInt},
			str("error", "Error", 1000),
			{Name: "objects", Title: "Objects", Type: TypeRows, MaxRows: 1001, Join: " ", Fields: []Field{
				{Name: "list", Title: "List", Type: TypeString, MaxLength: 1000, Required: true},
				str("key", "Key", 1000),
				{Name: "op", Title: "Change", Type: TypeChoice, Required: true, Options: []store.StatusValue{
					{Value: "create", Title: "created"}, {Value: "update", Title: "changed"}, {Value: "delete", Title: "deleted"},
					{Value: store.LogOpNote, Title: "comment or document"}, {Value: store.LogOpFailed, Title: "not changed"}}},
				hiddenField(Field{Name: "version", Title: "Version", Type: TypeInt}),
				hiddenField(str("record", "Record", 1000)),
			}, Description: "The records it changed, and the one it failed to change."},
			hiddenField(Field{Name: "changes", Title: "Changes", Type: TypeInt, Description: "How many changes of records it made."}),
			str("user", "User", 64),
			str("role", "Role", 32),
			{Name: "waitMs", Title: "Wait", Type: TypeInt, Unit: "ms", Description: "Until a Child was available, including starting one."},
			{Name: "processMs", Title: "Process", Type: TypeInt, Unit: "ms", Description: "The work itself."},
			hiddenField(Field{Name: "requestSize", Title: "Request size", Type: TypeInt, Unit: "B"}),
			hiddenField(Field{Name: "responseSize", Title: "Response size", Type: TypeInt, Unit: "B"}),
			hiddenField(Field{Name: "truncated", Title: "Cut off", Type: TypeBool, Description: "Request, response or debug output is not complete."}),
			hiddenField(str("requestId", "Request ID", 64)),
			hiddenField(str("sessionId", "Session", 64)),
			hiddenField(str("child", "Child", 64)),
			hiddenField(str("remoteAddr", "Client address", 100)),
			text("request", "Request"),
			text("response", "Response"),
			text("errorDetail", "Error details"),
			text("stack", "Stack trace"),
			text("debug", "Debug output"),
		}),
		DefaultSort: []Sort{{Field: "at", Desc: true}},
		Search:      []string{"action", "error", "user", "requestId", "sessionId"},
	}
}

func hiddenField(f Field) Field {
	f.Hidden = true
	return f
}
