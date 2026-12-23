package config

import "os"

// getenv adalah pembungkus tipis os.Getenv agar Load dapat diuji tanpa mengubah environment global.
var getenv = os.Getenv
