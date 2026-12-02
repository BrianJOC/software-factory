package softwarefactory

import "embed"

// EmbeddedTrellisFS bundles the canonical .trellis/recipes/*.recipe.yaml files and
// .trellis/model-routing.yaml into compiled CLIs so trellis-run works in any target
// repository even when the target repo does not vendor .trellis/recipes/.
//
//go:embed .trellis/recipes/*.recipe.yaml .trellis/model-routing.yaml
var EmbeddedTrellisFS embed.FS
