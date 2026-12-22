//go:build generate

package api

// FrontendSchema registers all routes without opening backends or serving requests.
// It is compiled only for the local frontend generator.
func FrontendSchema() ([]byte, error) {
	return routesOnlyServer().OpenAPI()
}
