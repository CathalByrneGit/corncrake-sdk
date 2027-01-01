// Package formatter writes a prepared return in the agency's file format.
package formatter

import "github.com/CathalByrneGit/corncrake-sdk/tenant"

// Format writes the return. Validate it first.
func Format(s *tenant.Submission) ([]byte, error) {
	cfg, err := tenant.Find(s.TenantID)
	if err != nil {
		return nil, err
	}
	return cfg.Format(s)
}

// FileName is a suitable name for the exported file.
func FileName(s *tenant.Submission) string {
	ext := "bin"
	if cfg := tenant.Get(s.TenantID); cfg != nil {
		ext = cfg.FileExtension
	}
	return s.TenantID + "_" + s.Period.String() + "." + ext
}
