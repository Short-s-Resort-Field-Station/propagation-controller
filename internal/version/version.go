package version

// Version is the propagationd release version.
const Version = "0.1.0"

// Build is stamped by the Makefile (git sha + UTC minute) so a running page can
// tell when the binary under it changed and reload itself.
var Build = "dev"
