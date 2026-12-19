package validation

import "net/url"

// URL validates absolute HTTP and HTTPS links.
type URL struct{}

// IsValidString IsValidString.
func (s *URL) IsValidString(value string) ([]string, error) {
	parsed, err := url.Parse(value)
	if err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Hostname() != "" {
		return []string{}, nil
	}

	return []string{URLInvalidFormat}, nil
}

// IsValidInt32 IsValidInt32.
func (s *URL) IsValidInt32(int32) ([]string, error) {
	return []string{URLInvalidFormat}, nil
}
