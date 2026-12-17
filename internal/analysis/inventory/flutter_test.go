package inventory

import "testing"

// An app of Flutter is recognized by its dependency on the SDK; a plain
// Dart package is not one.
func TestFlutterFramework(t *testing.T) {
	app := "name: shop\ndependencies:\n  flutter:\n    sdk: flutter\n  http: ^1.2.0\n"
	if fw, _ := detectFrameworks(map[string][]byte{"pubspec.yaml": []byte(app)}); len(fw) != 1 || fw[0] != "Flutter" {
		t.Errorf("app: %v", fw)
	}
	pkg := "name: tool\nenvironment:\n  sdk: '>=3.0.0 <4.0.0'\ndependencies:\n  args: ^2.4.0\n"
	if fw, _ := detectFrameworks(map[string][]byte{"pubspec.yaml": []byte(pkg)}); len(fw) != 0 {
		t.Errorf("package: %v", fw)
	}
	if langByExt[".dart"] != "Dart" {
		t.Error("Dart is not a language of the inventory")
	}
}
