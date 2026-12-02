package catalogeditor

// ReconcileInput is assembled from persisted data by the server. No seller
// identifier, image URL or replacement text is accepted from a browser.
type ReconcileInput struct {
	Channel, Link, BoundID, Revision, Mode, Status string
	Request                                        Request
	Baseline                                       *SitePhotoBaseline
}
type FieldDifference struct {
	Field    string `json:"field"`
	Label    string `json:"label"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
	Status   string `json:"status"`
	Action   string `json:"action,omitempty"`
	Note     string `json:"note,omitempty"`
}
type ReconcileView struct {
	RemoteID string            `json:"remoteId"`
	Fields   []FieldDifference `json:"fields"`
	Version  string            `json:"version"`
}
