package symbols

import "testing"

// The named arguments of a C# attribute keep their name: «Roles» and
// «Policy» are told apart.
func TestCSharpAttributeArgumentNames(t *testing.T) {
	src := "[Authorize(Policy = \"P\", Roles = \"Ops\")]\npublic class A {\n [HttpGet(\"x\", Name = \"getX\")]\n public int G(int id = 3) { return F(id, name: \"n\"); }\n}\n"
	f, err := ExtractFile("csharp", "A.cs", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, a := range f.Annotations {
		got += a.Name + "("
		for _, x := range a.Args {
			got += x.Key + "=" + x.Value + ";"
		}
		got += ")"
	}
	if want := "Authorize(Policy=P;Roles=Ops;)HttpGet(=x;Name=getX;)"; got != want {
		t.Errorf("annotations: %s, want %s", got, want)
	}
	for _, c := range f.Calls {
		if c.Name == "F" && (len(c.Args) != 2 || c.Args[0].Key != "" || c.Args[1].Key != "name") {
			t.Errorf("call arguments: %+v", c.Args)
		}
	}
}
