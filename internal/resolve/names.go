package resolve

type packageRef struct {
	Repository string
	Package    string
}

func (r packageRef) String() string {
	return r.Repository + ":" + r.Package
}
