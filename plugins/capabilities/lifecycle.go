package capabilities

// Lifecycle provides plugin lifecycle hooks.
// This capability allows plugins to perform initialization when loaded,
// such as establishing connections, starting background processes, or
// validating configuration.
//
// The OnInit function is called every time the plugin is loaded: when Navidrome
// starts, when the plugin is enabled, and when it is reloaded after a settings change.
//
//nd:capability name=lifecycle
type Lifecycle interface {
	// OnInit is called after a plugin is fully loaded with all services registered.
	// Plugins can use this function to perform one-time initialization tasks.
	// Errors are logged but will not prevent the plugin from being loaded.
	//nd:export name=nd_on_init
	OnInit() error
}
