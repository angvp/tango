package admin

import "time"

// SetPreviewTimeoutForTest shortens the preview renderer deadline for one
// test and returns the function that restores it. It is only compiled into
// the package's tests.
func SetPreviewTimeoutForTest(d time.Duration) func() {
	previous := previewTimeout
	previewTimeout = d
	return func() { previewTimeout = previous }
}

// CountPasswordComparisonsForTest counts the password comparisons login makes
// and returns the count and the function that restores the real comparison.
func CountPasswordComparisonsForTest() (count *int, restore func()) {
	previous := comparePassword
	count = new(int)
	comparePassword = func(hash, password []byte) error {
		*count++
		return previous(hash, password)
	}
	return count, func() { comparePassword = previous }
}

// TokenPaletteForTest exposes the colour tokens so tests in admin_test can
// check the served stylesheet against them.
var TokenPaletteForTest = palette

// SealFlashAtForTest mints a flash cookie value for sessionToken issued at the
// given time, without the catalog check setFlash applies, so tests can present
// a genuinely signed value that names an outcome the admin never sets, or one
// older than its lifetime.
var SealFlashAtForTest = sealFlashAt
