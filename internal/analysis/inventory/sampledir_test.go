package inventory

import "testing"

func TestIsSampleDir(t *testing.T) {
	for dir, want := range map[string]bool{
		"samples":                              true,
		"docs/examples":                        true,
		"pkg/Demo":                             true,
		"src/main/java/com/acme/samples":       false, // a package of the product
		"svc/src/main/kotlin/io/acme/demo":     false,
		"samples/app/src/main/java/com/acme/x": false, // not itself a sample dir; its parent is never entered
		"src/main/resources/examples":          true,
		"src/orders":                           false,
	} {
		if got := IsSampleDir(dir); got != want {
			t.Errorf("IsSampleDir(%q) = %v, want %v", dir, got, want)
		}
	}
}
