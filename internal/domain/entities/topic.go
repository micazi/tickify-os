package entities

// Topic describes a managed Feed/Tick topic with a case-insensitive unique name.
type Topic struct {
	Name        string
	Description string
	CreatedAt   string
}
