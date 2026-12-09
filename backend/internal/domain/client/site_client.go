package client

type SiteClient struct {
	FullName         string // Original SITE title, including whitespace.
	UnstructuredName string
	ID               int64
	ShortName        string
	LastName         string
	Birthday         *Date
}
