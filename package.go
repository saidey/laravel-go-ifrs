// Package ifrs provides double-entry accounting for Laravel Go.
// It is an independent Go port in progress inspired by Eloquent IFRS.
package ifrs

import laravel "go.laravel.com"

// Package installs the accounting migrations in a Laravel Go application.
type Package struct{}

var _ laravel.Package = (*Package)(nil)

// New returns the package to add to laravel.Options.Packages.
func New() *Package { return &Package{} }

// Register registers migrations without changing the application's users table.
func (*Package) Register(app *laravel.Registrar) error {
	app.Migrations(Migrations()...)
	return nil
}
