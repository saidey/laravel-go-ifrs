# laravel-go-ifrs

Double-entry accounting for [Laravel Go](https://laravel.com/go), inspired by [Eloquent IFRS](https://github.com/ekmungai/eloquent-ifrs).

> Early development: this is an independent Go port in progress. Full feature parity and IFRS reporting are not yet implemented.

## Acknowledgments

Thank you to **Edward Mungai** and all contributors to **[ekmungai/eloquent-ifrs](https://github.com/ekmungai/eloquent-ifrs)** for creating and maintaining the original package. Its accounting model, documentation, and worked examples are the foundation for this Go effort.

The original project is released under the MIT license. Its copyright and license notice will be preserved in this repository. This project is independently maintained and is not an official Laravel or Eloquent IFRS release.

## Development

The first implementation targets Laravel Go `v0.1.1` and Go `1.27`, with package migrations, entity-scoped journals, exact decimal amounts, reporting periods, and a trial balance. Source, tests, installation instructions, and a feature parity roadmap are being prepared.
