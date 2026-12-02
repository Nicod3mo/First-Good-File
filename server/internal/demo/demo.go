// Package demo embeds the seeded demo served by GET /api/demo. The files are
// copies of the repository's demo/ directory (go:embed cannot reach outside
// the module); a test keeps them byte-for-byte equal.
package demo

import _ "embed"

// Filename is the name the demo file is presented under.
const Filename = "stock.csv"

// CSV is demo/stock.csv: six seeded rows.
//
//go:embed stock.csv
var CSV string

// Recipe is demo/recipe.json, the default first-good-file.recipe.v1 recipe.
//
//go:embed recipe.json
var Recipe []byte
