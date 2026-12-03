package server

import (
	"net/http"
	"reflect"
	"strconv"

	"github.com/danielgtaylor/huma/v2"
	"github.com/micazi/tickify-os/internal/domain/entities"
)

const schemaPrefix = "#/components/schemas/"

func ptr[T any](v T) *T { return &v }

func publicSchemaName(t reflect.Type, hint string) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	names := map[string]string{
		"NotificationTickRequest":    "NotificationTickRequest",
		"ProgressTickRequest":        "ProgressTickRequest",
		"ProgressChildRequest":       "ProgressChildRequest",
		"DecisionTickRequest":        "DecisionTickRequest",
		"TickResponse":               "TickResponse",
		"ProgressDetailsResponse":    "ProgressTickDetailsResponse",
		"DecisionDetailsResponse":    "DecisionTickDetailsResponse",
		"DecisionAuditEventResponse": "DecisionAuditEventResponse",
		"ErrorModel":                 "ErrorResponse",
		"ErrorDetail":                "ErrorDetailResponse",
	}
	if name := names[t.Name()]; name != "" {
		return name
	}
	return huma.DefaultSchemaNamer(t, hint)
}

func documentPublicAPI(api huma.API) {
	spec := api.OpenAPI()
	spec.Info.Description = "Send Notifications, report Progress, or request a Decision from a script or service. Create a Ticker in the Tickify dashboard, grant the Tick types and Topics it needs, and copy its key when shown. Authorize requests with that key as a Bearer token. Use a fresh external ID for each Progress run, and use the returned server ID to retrieve or cancel a Decision."
	spec.Tags = []*huma.Tag{
		{Name: "Notification Ticks", Description: "Send immutable, one-time notifications."},
		{Name: "Decision Ticks", Description: "Ask for human input, retrieve the result, or cancel a Decision."},
		{Name: "Progress Ticks", Description: "Create and update percentage or raw progress, including child jobs."},
	}
	schemas := spec.Components.Schemas.Map()
	describePublicSchemas(schemas)
	for kind, name := range map[string]string{
		"notification": "NotificationTickResponse",
		"progress":     "ProgressTickResponse",
		"decision":     "DecisionTickResponse",
	} {
		base := *schemas["TickResponse"]
		base.Title = name
		base.Description = "A " + kind + " Tick returned by the server, including its identity, content, timestamps, and event sequence."
		base.Properties = make(map[string]*huma.Schema)
		for field, property := range schemas["TickResponse"].Properties {
			if (field == "progress" || field == "decision") && field != kind {
				continue
			}
			base.Properties[field] = property
		}
		typeProperty := *base.Properties["type"]
		typeProperty.Enum = []any{kind}
		base.Properties["type"] = &typeProperty
		base.Required = append([]string(nil), base.Required...)
		if kind != "notification" {
			base.Required = append(base.Required, kind)
		}
		base.PrecomputeMessages()
		schemas[name] = &base
	}
	children := *schemas["ProgressTickDetailsResponse"].Properties["children"]
	children.Items = &huma.Schema{Ref: schemaPrefix + "ProgressTickResponse"}
	schemas["ProgressTickDetailsResponse"].Properties["children"] = &children

	notify := spec.Paths["/api/v1/notify"].Post
	notify.Tags = []string{"Notification Ticks"}
	notify.Description = "Creates an immutable Notification Tick. Only title is required; priority defaults to normal. Use the web dashboard to obtain a Ticker Key that allows notification Ticks."
	notify.RequestBody.Content["application/json"].Examples = map[string]*huma.Example{
		"notification": docExample("Backup finished", "POST /api/v1/notify. The image is displayed in the Tick; url links to related information.", map[string]any{"title": "Backup finished", "message": "All files were backed up successfully.", "priority": "normal", "image_url": "https://example.com/backup.png", "url": "https://example.com/backups/42"}),
	}
	notification := exampleBaseTick("notification", "Backup finished")
	notification.Message = "All files were backed up successfully."
	notification.ImageURL = "https://example.com/backup.png"
	notification.URL = "https://example.com/backups/42"
	notify.Responses = map[string]*huma.Response{"201": documentedSuccess("Notification created.", "NotificationTickResponse", map[string]*huma.Example{"created": docExample("Created Notification", "A notification has no status or progress/decision details.", notification)})}
	documentErrors(notify, "notification", true, false, false)

	progress := spec.Paths["/api/v1/progress/{external_id}"]
	progress.Put.Tags = []string{"Progress Ticks"}
	progress.Put.Description = "The first request creates the external ID (201); later requests update it (200). Supply title, progress_type, and sequence at creation. Raw mode also requires raw_total. Every new update needs a higher sequence. Value updates send raw_current or percentage according to the immutable progress_type; metadata/status-only updates are also supported. Exact retries of the latest sequence and content are a no-op. Use a fresh external ID for a new run. Parent progress is derived from its children once children exist."
	progress.Put.RequestBody.Content["application/json"].Examples = progressRequestExamples()
	progress.Put.Responses = map[string]*huma.Response{
		"201": documentedSuccess("Root or child Progress Tick created.", "ProgressTickResponse", map[string]*huma.Example{
			"percentage": docExample("Percentage job created", "Creation starts ongoing at zero unless an initial value is supplied.", exampleProgressTick("backup", "percentage", 0, "ongoing", 1)),
			"raw":        docExample("Raw job created", "Raw totals and current values use the same units.", exampleProgressTick("export", "raw", 0, "ongoing", 1)),
			"children":   docExample("Parent with child jobs", "Children inherit raw mode and reserve 500 + 1000 units of the 1500-unit parent.", exampleParentTick()),
		}),
		"200": documentedSuccess("Progress updated, or an identical latest-sequence retry returned unchanged.", "ProgressTickResponse", map[string]*huma.Example{
			"percentage": docExample("Percentage updated", "A percentage job at 34%.", exampleProgressTick("backup", "percentage", 34, "ongoing", 2)),
			"raw":        docExample("Raw value updated", "540 of 1500 units is 36%.", exampleProgressTick("export", "raw", 540, "ongoing", 2)),
			"completed":  docExample("Explicitly completed", "Reaching 100% alone does not complete a job; send status completed.", exampleProgressTick("backup", "percentage", 100, "completed", 3)),
		}),
	}
	documentErrors(progress.Put, "progress", true, true, true)
	progress.Get.Tags = []string{"Progress Ticks"}
	progress.Get.Description = "Retrieve a Progress Tick owned by this Ticker. A root includes its children. external_id is the caller's job ID, such as backup or pipeline.upload; it is not the server-generated Tick ID."
	progress.Get.Responses = map[string]*huma.Response{"200": documentedSuccess("Owned Progress Tick found.", "ProgressTickResponse", map[string]*huma.Example{"progress": docExample("Current raw progress", "The root includes its own calculated percentage.", exampleProgressTick("export", "raw", 540, "ongoing", 2)), "children": docExample("Parent and child jobs", "Children are nested Progress Tick responses.", exampleParentTick())})}
	documentErrors(progress.Get, "progress", false, true, false)

	decide := spec.Paths["/api/v1/decide"].Post
	decide.Tags = []string{"Decision Ticks"}
	decide.Description = "Without await=true, provide a future UTC deadline_at and retrieve the result later. With ?await=true, provide timeout_seconds instead; the connection stays open until resolution or timeout. Do not send both timing fields. default_option is optional. Retries with the same request_id and identical content return the same Tick (200) without extending its deadline; changed content conflicts (409). New Decisions return 201 even when the await response contains a final result."
	decide.RequestBody.Content["application/json"].Examples = decisionRequestExamples()
	decisionExamples := map[string]*huma.Example{
		"awaiting":  docExample("Awaiting a Decision", "Non-await creation returns immediately; use the returned server id to retrieve or cancel it.", exampleDecisionTick("awaiting_decision")),
		"chosen":    docExample("Await resolved by a person", "An await request returns the selected option after a person responds in the dashboard.", exampleDecisionTick("chosen")),
		"timed-out": docExample("Await timed out with a default", "The status remains timed_out; selected_option records the optional fallback.", exampleDecisionTick("timed_out")),
	}
	decide.Responses = map[string]*huma.Response{"201": documentedSuccess("New Decision created; await mode returns after resolution.", "DecisionTickResponse", decisionExamples), "200": documentedSuccess("An identical request_id/content retry returned the existing Decision.", "DecisionTickResponse", decisionExamples)}
	documentErrors(decide, "decision", true, false, true)
	decisions := spec.Paths["/api/v1/decisions/{id}"]
	decisions.Get.Tags = []string{"Decision Ticks"}
	decisions.Get.Description = "Retrieve a Decision owned by this Ticker using its server-generated id. This read also enforces the deadline. selected_option may be null; inspect status and resolution_reason to distinguish a human choice, timeout, or cancellation."
	decisions.Get.Responses = map[string]*huma.Response{"200": documentedSuccess("Owned Decision found, including its current state and audit trail.", "DecisionTickResponse", map[string]*huma.Example{"awaiting": decisionExamples["awaiting"], "chosen": decisionExamples["chosen"], "timed-out": decisionExamples["timed-out"], "cancelled": docExample("Cancelled without a fallback", "Explicit cancellation does not select default_option.", exampleDecisionTick("cancelled"))})}
	documentErrors(decisions.Get, "decision", false, true, false)
	decisions.Delete.Tags = []string{"Decision Ticks"}
	decisions.Delete.Description = "Cancel an awaiting Decision owned by this Ticker. Explicit cancellation never selects a default option. A terminal Decision cannot be cancelled again (409); at or after its deadline timeout wins."
	decisions.Delete.Responses = map[string]*huma.Response{"200": documentedSuccess("Decision cancelled without selecting a fallback.", "DecisionTickResponse", map[string]*huma.Example{"cancelled": docExample("Cancelled", "selected_option stays null even when default_option exists.", exampleDecisionTick("cancelled"))})}
	documentErrors(decisions.Delete, "decision", false, true, true)

	for _, op := range []*huma.Operation{progress.Put, progress.Get, decide, decisions.Get, decisions.Delete} {
		for _, param := range op.Parameters {
			switch param.Name {
			case "external_id":
				param.Description = "Ticker-scoped job ID: 1–64 ASCII letters, digits, underscores, or hyphens per segment. Use root.child for one child level. Example variants below specify their own IDs."
				param.Example = "backup"
			case "id":
				param.Description = "Server-generated Decision Tick id returned by POST /api/v1/decide."
				param.Example = "tick_decision_example"
			case "await":
				param.Description = "false (default): return immediately and require deadline_at. true: keep the request open and require timeout_seconds. The await body example must be sent with ?await=true."
				param.Example = false
			}
		}
	}
}

func docExample(summary, description string, value any) *huma.Example {
	return &huma.Example{Summary: summary, Description: description, Value: value}
}

func documentedSuccess(description, schema string, examples map[string]*huma.Example) *huma.Response {
	return &huma.Response{Description: description, Content: map[string]*huma.MediaType{"application/json": {Schema: &huma.Schema{Ref: schemaPrefix + schema}, Examples: examples}}}
}

func documentErrors(op *huma.Operation, kind string, body, notFound, conflict bool) {
	errs := map[int][2]string{
		401: {"Missing, invalid, or revoked Ticker Key. Send Authorization: Bearer <key>.", "Ticker Key required"},
		403: {"This Ticker does not allow the requested Tick type or topic.", "Ticker Key does not allow this Tick type"},
		500: {"An unexpected server or storage error occurred. This example shows an unavailable key lookup.", "could not verify Ticker Key"},
	}
	if body {
		errs[400] = [2]string{"Invalid JSON or a domain rule was violated. This example uses an unsupported priority.", "priority must be normal, high, or urgent"}
		errs[408] = [2]string{"The request body was not received within the server's body-read timeout.", "request body read timeout"}
		errs[413] = [2]string{"The request body exceeds the 1 MiB limit.", "request body is too large limit=1048576 bytes"}
		errs[422] = [2]string{"The request does not match the required JSON field names or types.", "validation failed"}
	}
	if notFound {
		errs[404] = [2]string{"The Tick does not exist or belongs to another Ticker.", "Tick not found"}
	}
	if conflict {
		errs[409] = [2]string{"Conflicting content, sequence, or lifecycle state. Retrieve the Tick before retrying with corrected input.", entities.ErrConflict.Error()}
	}
	if op.OperationID == "create-decision" {
		errs[http.StatusServiceUnavailable] = [2]string{"Graceful shutdown interrupted the await request. The Decision remains persisted with its original deadline. After restart, retrieve it by its server ID or resend the same await request with the original request_id and body.", entities.ErrServerShuttingDown.Error()}
	}
	for code, description := range errs {
		problem := &huma.ErrorModel{Title: http.StatusText(code), Status: code, Detail: description[1]}
		if code == 422 {
			field := "title"
			value := map[string]any{}
			if kind == "progress" {
				field = "sequence"
			}
			if kind == "decision" {
				field = "options"
				value = map[string]any{"title": "Test", "request_id": "no-options"}
			}
			problem.Errors = []*huma.ErrorDetail{{Message: "expected required property " + field + " to be present", Location: "body", Value: value}}
		}
		op.Responses[strconv.Itoa(code)] = &huma.Response{Description: description[0], Content: map[string]*huma.MediaType{"application/problem+json": {Schema: &huma.Schema{Ref: schemaPrefix + "ErrorResponse"}, Examples: map[string]*huma.Example{"error": docExample(http.StatusText(code), description[0], problem)}}}}
	}
	if op.Method != http.MethodGet {
		forbidden := op.Responses["403"]
		forbidden.Description += " A browser write with an Origin that differs from the configured public URL is rejected before authentication with text/plain instead."
		forbidden.Content["text/plain"] = &huma.MediaType{
			Schema:   &huma.Schema{Type: "string", Description: "Plain-text response from the server's browser Origin check."},
			Examples: map[string]*huma.Example{"origin-not-allowed": docExample("Browser Origin rejected", "Send browser requests from the allowed dashboard origin. CLI requests normally omit Origin.", "origin not allowed\n")},
		}
	}
}

func progressRequestExamples() map[string]*huma.Example {
	return map[string]*huma.Example{
		"create-percentage":          docExample("Create percentage progress", "PUT /api/v1/progress/backup. Use a fresh ID for each execution.", map[string]any{"title": "Nightly backup", "progress_type": "percentage", "sequence": 1, "percentage": 0}),
		"update-percentage":          docExample("Update percentage progress", "PUT /api/v1/progress/backup after creation. The sequence increases per Tick.", map[string]any{"sequence": 2, "percentage": 34}),
		"complete":                   docExample("Complete a job", "PUT /api/v1/progress/backup after sequence 2. Explicit completion fills a leaf to 100%.", map[string]any{"sequence": 3, "status": "completed"}),
		"create-raw":                 docExample("Create raw progress", "PUT /api/v1/progress/export. raw_total is required and immutable.", map[string]any{"title": "Export files", "progress_type": "raw", "raw_total": 1500, "raw_current": 0, "sequence": 1}),
		"update-raw":                 docExample("Update raw progress", "PUT /api/v1/progress/export. Send raw_current for a raw job, not percentage.", map[string]any{"sequence": 2, "raw_current": 540}),
		"create-children":            docExample("Create a raw parent with children", "PUT /api/v1/progress/pipeline. Children inherit raw mode; their totals reserve the parent's units.", map[string]any{"title": "Process files", "progress_type": "raw", "raw_total": 1500, "sequence": 1, "children": []map[string]any{{"id": "upload", "title": "Upload files", "raw_total": 500}, {"id": "process", "title": "Process files", "raw_total": 1000}}}),
		"update-child":               docExample("Update a raw child", "PUT /api/v1/progress/pipeline.upload after creating pipeline. Child sequences are independent and bundled children start at zero.", map[string]any{"sequence": 1, "raw_current": 250}),
		"create-percentage-children": docExample("Create a percentage parent with a child", "PUT /api/v1/progress/deploy. The build child reserves 30 points of the parent's 100-point budget.", map[string]any{"title": "Deploy release", "progress_type": "percentage", "sequence": 1, "children": []map[string]any{{"id": "build", "title": "Build package", "allocation": 30}}}),
		"update-percentage-child":    docExample("Update a percentage child", "PUT /api/v1/progress/deploy.build after creating deploy. At 50% complete the child contributes 15 points to its parent.", map[string]any{"sequence": 1, "percentage": 50}),
	}
}

func decisionRequestExamples() map[string]*huma.Example {
	options := []DecisionOption{{ID: "deploy", Label: "Deploy now"}, {ID: "abort", Label: "Abort"}}
	return map[string]*huma.Example{
		"deadline": docExample("Return immediately, retrieve later", "POST /api/v1/decide without await=true. Replace the illustrative deadline with your own future UTC timestamp.", map[string]any{"request_id": "deploy-release-42", "title": "Deploy release 42?", "options": options, "deadline_at": "2099-01-01T12:02:00Z", "default_option": "abort", "priority": "high"}),
		"await":    docExample("Wait for up to two minutes", "POST /api/v1/decide?await=true. Set the await query parameter to true when using this body. No deadline_at is sent.", map[string]any{"request_id": "deploy-release-43", "title": "Deploy release 43?", "options": options, "timeout_seconds": 120, "default_option": "abort", "priority": "urgent"}),
	}
}

func exampleBaseTick(kind, title string) TickResponse {
	return TickResponse{ID: "tick_" + kind + "_example", TickerID: "ticker_example", TickerName: "Backup service", EventSequence: 42, Type: kind, Title: title, Priority: "normal", CreatedAt: "2026-11-25T12:00:00Z", UpdatedAt: "2026-11-25T12:00:00Z"}
}

func exampleProgressTick(id, mode string, current float64, status string, sequence int64) TickResponse {
	tick := exampleBaseTick("progress", "Nightly backup")
	tick.Progress = &ProgressDetailsResponse{ExternalID: id, ProgressType: mode, Percentage: current, Status: status, Sequence: sequence, InactivityTimeoutSeconds: 600, LastActivityAt: tick.UpdatedAt}
	if mode == "raw" {
		tick.Title = "Export files"
		tick.Progress.RawTotal = ptr(int64(1500))
		tick.Progress.RawCurrent = ptr(int64(current))
		tick.Progress.Percentage = current / 1500 * 100
	}
	return tick
}

func exampleParentTick() TickResponse {
	tick := exampleProgressTick("pipeline", "raw", 0, "ongoing", 1)
	tick.Title = "Process files"
	for _, child := range []struct {
		id, title string
		total     int64
	}{{"upload", "Upload files", 500}, {"process", "Process files", 1000}} {
		item := exampleProgressTick("pipeline."+child.id, "raw", 0, "ongoing", 0)
		item.ID = "tick_child_" + child.id
		item.Title = child.title
		item.Progress.ParentID = ptr(tick.ID)
		item.Progress.RawTotal = ptr(child.total)
		tick.Progress.Children = append(tick.Progress.Children, item)
	}
	return tick
}

func exampleDecisionTick(status string) TickResponse {
	tick := exampleBaseTick("decision", "Deploy release 42?")
	tick.Priority = "high"
	d := &DecisionDetailsResponse{RequestID: "deploy-release-42", DeadlineAt: "2099-01-01T12:02:00Z", Options: []DecisionOption{{ID: "deploy", Label: "Deploy now"}, {ID: "abort", Label: "Abort"}}, DefaultOption: ptr("abort"), Status: status, Audit: []DecisionAuditEventResponse{{Event: "created", Actor: "ticker", At: tick.CreatedAt}}}
	if status != "awaiting_decision" {
		actor, reason := "admin", "human_choice"
		d.SelectedOption = ptr("deploy")
		if status == "timed_out" {
			actor, reason = "system", "deadline_reached"
			d.SelectedOption = ptr("abort")
		}
		if status == "cancelled" {
			actor, reason = "ticker", "explicit_cancellation"
			d.SelectedOption = nil
		}
		d.ResolvedBy = ptr(actor)
		d.ResolutionReason = ptr(reason)
		d.ResolvedAt = ptr("2026-11-25T12:02:00Z")
		if status == "chosen" {
			d.ResolvedAt = ptr("2026-11-25T12:01:00Z")
		}
		tick.UpdatedAt = *d.ResolvedAt
		if status != "cancelled" {
			d.Await = true
			d.TimeoutSeconds = ptr(int64(120))
			d.RequestID = "deploy-release-43"
			tick.Title = "Deploy release 43?"
			tick.Priority = "urgent"
			d.DeadlineAt = "2026-11-25T12:02:00Z"
		}
		d.Audit = append(d.Audit, DecisionAuditEventResponse{Event: status, Actor: actor, OptionID: d.SelectedOption, At: *d.ResolvedAt})
	}
	tick.Decision = d
	return tick
}

func describePublicSchemas(schemas map[string]*huma.Schema) {
	common := map[string]string{
		"title":     "Tick title. Required on creation; 1–200 characters after trimming. Omit on progress updates to preserve it.",
		"message":   "Optional message, up to 4000 characters. On progress updates an empty string clears it; omission preserves it.",
		"image_url": "Optional direct HTTP/HTTPS image URL displayed in the Tick. Up to 2048 characters; empty clears it on progress updates.",
		"url":       "Optional related HTTP/HTTPS destination URL, up to 2048 characters; separate from the displayed image.",
		"priority":  "normal (default), high, or urgent. Omission on a progress update preserves its current value.",
		"topics":    "Optional list of up to 20 managed Topic names (case-insensitive). Topics must already exist; restricted Tickers may only use allowed Topics.",
	}
	fields := map[string]map[string]string{
		"NotificationTickRequest": common,
		"ProgressTickRequest": {
			"sequence":                   "Required positive integer for every request. Increase per Tick; an exact retry of the latest sequence/content is a no-op.",
			"progress_type":              "Required on creation: percentage or raw. Immutable afterwards; children inherit their parent's type.",
			"raw_total":                  "Required positive integer when creating raw progress; immutable. Maximum 9007199254740991. A child total reserves parent units.",
			"raw_current":                "Raw jobs only: integer from zero to raw_total. Defaults to zero on creation. Do not send percentage for a raw job.",
			"percentage":                 "Percentage jobs only: finite number from 0 to 100, default zero on creation. Do not send raw_current for percentage jobs.",
			"allocation":                 "Required when creating a child under a percentage parent. Positive share of its parent's 100-point budget; immutable.",
			"status":                     "ongoing, completed, or failed. Creation starts ongoing. Explicit leaf completion fills its total; 100% alone is still ongoing.",
			"inactivity_timeout_seconds": "Seconds before inactivity fails an ongoing job. Defaults to 600; zero disables it. Maximum 31536000. Child activity refreshes its parent.",
			"children":                   "Optional initial child definitions, only on root creation. At most 50 children; allocated totals cannot exceed the parent's capacity.",
		},
		"DecisionTickRequest": {
			"request_id":      "Required caller-generated idempotency ID, 1–128 characters. Identical retries return the same Decision; changed content returns 409.",
			"options":         "Required list of 2–10 options with unique nonempty IDs (up to 64 characters) and labels (up to 120).",
			"default_option":  "Optional option ID selected on timeout or a detected await disconnection. Explicit cancellation never uses it.",
			"timeout_seconds": "Required only with ?await=true: integer from 1 to 86400 seconds. Do not include deadline_at.",
			"deadline_at":     "Required only without await=true: future RFC3339 UTC timestamp. Do not include timeout_seconds.",
		},
		"TickResponse": {
			"title": "Stored Tick title.", "message": "Optional stored message.", "image_url": "Optional image URL displayed by clients.",
			"url": "Optional related destination URL.", "priority": "Stored priority: normal, high, or urgent.", "topics": "Optional stored Topics.",
			"id": "Server-generated Tick ID. Use this ID to retrieve or cancel a Decision.", "ticker_id": "ID of the sending app that owns this Tick.", "ticker_name": "Server-stored name of the sending app.",
			"event_sequence": "Monotonic server event number, separate from the progress client's sequence.", "type": "Tick type: notification, progress, or decision.",
			"created_at": "Creation time in UTC RFC3339 format.", "updated_at": "Last update time in UTC RFC3339 format.",
			"progress": "Present on Progress Ticks only; current values, status, sequencing, and optional child Ticks.", "decision": "Present on Decision Ticks only; timing, options, resolution, and audit trail.",
		},
		"ProgressChildRequest": {
			"id":         "Required child identifier, 1–64 ASCII letters, digits, underscores, or hyphens; do not include the parent prefix or a dot.",
			"raw_total":  "Required for raw parents: positive raw units reserved from the parent's raw_total. Immutable after creation.",
			"allocation": "Required for percentage parents: positive share of the parent's 100-point budget. Immutable after creation.",
		},
		"ProgressTickDetailsResponse": {
			"external_id":                "Ticker-scoped caller job ID. Child IDs have the form root.child.",
			"parent_id":                  "Server-generated parent Tick ID, present only for child jobs.",
			"progress_type":              "Immutable progress mode inherited by children: raw or percentage.",
			"raw_total":                  "Immutable total raw units. Present on raw jobs only.",
			"raw_current":                "Current raw units. Present on raw jobs only; a parent derives this from its children.",
			"percentage":                 "Calculated completion percentage, present for both raw and percentage modes.",
			"allocation":                 "Share of the parent reserved by a percentage child. Absent on roots and raw children.",
			"status":                     "ongoing, completed, or failed. A value of 100% can still have ongoing status.",
			"sequence":                   "Latest accepted client sequence for this individual Tick; bundled children start at zero.",
			"inactivity_timeout_seconds": "Configured inactivity timeout; zero means disabled.",
			"last_activity_at":           "Last activity time in UTC RFC3339 format; child activity also refreshes the parent.",
			"acknowledged":               "Whether a failed root has been acknowledged in the dashboard.",
			"children":                   "Nested child Progress Tick responses, present on a parent with children.",
		},
		"DecisionTickDetailsResponse": {
			"request_id":        "Caller-generated idempotency ID from the creation request.",
			"await":             "Whether this Decision was created with await=true.",
			"timeout_seconds":   "Configured wait duration, present for await-mode Decisions only.",
			"deadline_at":       "Authoritative expiry time in UTC RFC3339 format, also calculated for await mode.",
			"options":           "Available option IDs and their human-readable labels.",
			"default_option":    "Optional fallback option ID, or null when no default was configured.",
			"status":            "awaiting_decision, chosen, timed_out, or cancelled.",
			"selected_option":   "Chosen or fallback option ID; null while awaiting and when resolving without a selection.",
			"resolved_by":       "Actor responsible for resolution, or null while awaiting.",
			"resolution_reason": "human_choice, deadline_reached, explicit_cancellation, or client_disconnected; null while awaiting.",
			"resolved_at":       "Resolution time in UTC RFC3339 format, or null while awaiting.",
			"audit":             "Ordered audit events covering creation and any resolution.",
		},
		"DecisionOption":             {"id": "Unique option identifier used for selections and defaults.", "label": "Human-readable option label displayed to the administrator."},
		"DecisionAuditEventResponse": {"event": "created or the terminal Decision status.", "actor": "Actor that created or resolved the Decision.", "option_id": "Selected option ID, or null for events without a selection.", "at": "Event time in UTC RFC3339 format."},
	}
	for _, name := range []string{"ProgressTickRequest", "DecisionTickRequest", "ProgressChildRequest"} {
		for field, description := range common {
			if schemas[name].Properties[field] != nil {
				fields[name][field] = description
			}
		}
	}
	fields["ProgressTickRequest"]["topics"] = "Optional list of up to 20 managed Topic names set once on root creation. Immutable on updates (omitting or repeating the same Topics is allowed); disallowed on child jobs."
	for name, descriptions := range fields {
		for field, description := range descriptions {
			if property := schemas[name].Properties[field]; property != nil {
				property.Description = description
			}
		}
	}
	for name, description := range map[string]string{
		"NotificationTickRequest":     "Request body for POST /api/v1/notify. Only title is required; optional priority defaults to normal.",
		"ProgressTickRequest":         "Request body for PUT /api/v1/progress/{external_id}. sequence is always required; creation additionally requires title, progress_type, and the mode-specific total or child allocation. Updates preserve omitted fields.",
		"DecisionTickRequest":         "Request body for POST /api/v1/decide. title, request_id, and options are always required. The await query parameter determines whether timeout_seconds or deadline_at is required.",
		"TickResponse":                "Shared Tick response envelope. The endpoint-specific response schemas identify the type and require its corresponding details.",
		"ProgressChildRequest":        "Child definition on root creation. Requires id, title, and raw_total for raw parents or allocation for percentage parents. Inherits progress_type.",
		"ProgressTickDetailsResponse": "Progress-specific response data, including calculated percentage, lifecycle state, client sequence, and child Progress Ticks.",
		"DecisionTickDetailsResponse": "Decision-specific response data. Nullable resolution fields remain null until resolved; a timeout without a default may still have no selected option.",
		"DecisionOption":              "An option offered by a Decision; shared between its request and response.",
		"DecisionAuditEventResponse":  "One immutable event in the Decision audit trail.",
		"ErrorResponse":               "RFC 9457 problem response (application/problem+json). status matches the HTTP code; detail explains this occurrence, and errors may identify invalid fields.",
	} {
		schemas[name].Description = description
	}
}
