package public

// ChannelSummary is a release stream the Platform API caller can select.
type ChannelSummary struct {
	Name    string          `json:"name"`
	Default *ChannelRelease `json:"default,omitempty"`
}

type ChannelListing struct {
	Items []ChannelSummary `json:"items"`
}
