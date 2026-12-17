package symbols

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

const dartSample = `import 'package:http/http.dart' as http;
import 'package:dio/dio.dart';

const baseUrl = 'https://api.example.com';
const apiHost = String.fromEnvironment('API_HOST', defaultValue: 'http://localhost:8080');

enum Status { active, blocked }

@JsonSerializable()
class UserApi extends BaseApi with Logger implements Api {
  static const path = '/api/v1/users';
  final Dio _dio;
  UserApi(this._dio);

  factory UserApi.create() {
    return UserApi(Dio());
  }

  Future<User> fetchUser(String id) async {
    final res = await http.get(Uri.parse('$baseUrl/users/$id'));
    if (res.statusCode != 200 && id.isEmpty) {
      throw Exception('fail');
    }
    final r2 = await _dio.post(path + '/orders', data: {'a': 1});
    list.map((e) => e.name).toList();
    client?.send(req)..close();
    return User.fromJson(res.body);
  }

  @override
  String get name => describe(this);
  int abs();
}

mixin Logger on Base { void log(String m) { print(m); } }

void main() {
  runApp(const MyApp());
}
`

func TestDart(t *testing.T) {
	f, err := ExtractFile("dart", "lib/api.dart", []byte(dartSample))
	if err != nil {
		t.Fatal(err)
	}
	var fns []string
	for _, x := range f.Functions {
		fns = append(fns, fmt.Sprintf("%s|%s|%d-%d|c%d", x.Class, x.Name, x.Start, x.End, x.Complexity))
	}
	want := "UserApi|create|15-17|c1 UserApi|fetchUser|19-28|c3 UserApi|name|31-31|c1 Logger|log|35-35|c1 |main|37-39|c1"
	if got := strings.Join(fns, " "); got != want {
		t.Errorf("functions:\n got %s\nwant %s", got, want)
	}
	call := func(callee string) *model.Call {
		t.Helper()
		for i := range f.Calls {
			if f.Calls[i].Callee == callee {
				return &f.Calls[i]
			}
		}
		var all []string
		for _, c := range f.Calls {
			all = append(all, c.Callee)
		}
		t.Fatalf("no call to %s among %v", callee, all)
		return nil
	}
	get := call("http.get")
	if get.Name != "get" || !strings.Contains(get.Func, "UserApi.fetchUser") || get.Assign != "res" || len(get.Args) != 1 ||
		get.Args[0].Kind != "call" || len(get.Args[0].Parts) != 1 || get.Args[0].Parts[0].Kind != "template" || get.Args[0].Parts[0].Value != "${baseUrl}/users/${id}" {
		t.Errorf("http.get: %+v", *get)
	}
	post := call("_dio.post")
	if len(post.Args) != 2 || post.Args[0].Kind != "concat" || len(post.Args[0].Parts) != 2 || post.Args[0].Parts[0].Value != "path" || post.Args[0].Parts[1].Value != "/orders" ||
		post.Args[1].Key != "data" || post.Args[1].Kind != "object" {
		t.Errorf("_dio.post: %+v", *post)
	}
	if c := call("User.fromJson"); c.New || len(c.Args) != 1 || c.Args[0].Kind != "ident" || c.Args[0].Value != "res.body" {
		t.Errorf("User.fromJson: %+v", *c)
	}
	if c := call("client.send"); c.Name != "send" {
		t.Errorf("client?.send: %+v", *c)
	}
	call("client.send(req).close")
	call("list.map((e)=>e.name).toList")
	if c := call("MyApp"); !c.New || !strings.Contains(c.Func, "#main:") {
		t.Errorf("const MyApp(): %+v", *c)
	}
	if c := call("Dio"); !c.New {
		t.Errorf("Dio(): %+v", *c)
	}
	call("runApp")
	call("describe")

	var imps, consts, classes, anns []string
	for _, i := range f.Imports {
		imps = append(imps, i.Module+strings.Join(i.Names, ","))
	}
	for _, c := range f.Consts {
		consts = append(consts, c.Name+"="+c.Kind+":"+c.Value+"|"+c.Default)
	}
	for _, c := range f.Classes {
		classes = append(classes, c.Name+"<"+strings.Join(c.Bases, ","))
	}
	for _, a := range f.Annotations {
		anns = append(anns, a.Name+">"+a.TargetKind+":"+a.Target)
	}
	if got := strings.Join(imps, " "); got != "package:http/http.dart* as http package:dio/dio.dart" {
		t.Errorf("imports: %s", got)
	}
	if got := strings.Join(consts, " "); got != "baseUrl=string:https://api.example.com| apiHost=env:API_HOST|http://localhost:8080 path=string:/api/v1/users|" {
		t.Errorf("consts: %s", got)
	}
	if got := strings.Join(classes, " "); got != "UserApi<BaseApi,Logger,Api Logger<Base" {
		t.Errorf("classes: %s", got)
	}
	if got := strings.Join(anns, " "); got != "JsonSerializable>class:UserApi override>function:name" {
		t.Errorf("annotations: %s", got)
	}
	if len(f.Enums) != 1 || f.Enums[0].Name != "Status" || strings.Join(f.Enums[0].Members, ",") != "active,blocked" {
		t.Errorf("enums: %+v", f.Enums)
	}
	if LangKeyForPath("lib/a.dart") != "dart" || !IsGenerated("lib/user.g.dart", nil) || !IsTestPath("test/a_test.dart") {
		t.Error("paths")
	}
}

// DART_DIR=<repo> prints what is read from a real project.
func TestDartDir(t *testing.T) {
	dir := os.Getenv("DART_DIR")
	if dir == "" {
		t.Skip()
	}
	files, fns, calls, bad := 0, 0, 0, 0
	_ = walkDart(dir, func(p string, src []byte) {
		f, err := ExtractFile("dart", p, src)
		if err != nil {
			bad++
			return
		}
		files++
		fns += len(f.Functions)
		calls += len(f.Calls)
	})
	t.Logf("files=%d functions=%d calls=%d failed=%d", files, fns, calls, bad)
}

func walkDart(dir string, fn func(p string, src []byte)) error {
	es, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range es {
		p := dir + "/" + e.Name()
		switch {
		case e.IsDir() && !strings.HasPrefix(e.Name(), "."):
			_ = walkDart(p, fn)
		case strings.HasSuffix(e.Name(), ".dart") && e.Type().IsRegular():
			if b, err := os.ReadFile(p); err == nil {
				fn(p, b)
			}
		}
	}
	return nil
}
