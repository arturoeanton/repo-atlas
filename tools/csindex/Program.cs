// repoatlas-csindex: Roslyn semantic index of a C# repository.
//
//   repoatlas-csindex <repo-dir> [--refs <file>]   → one JSON document on stdout
//
// It parses every .cs file and binds them in a single compilation whose
// references are the .NET runtime's own assemblies and, with --refs, the
// assemblies listed in that file (one path per line: the public SDK packages
// RepoAtlas fetched). There is no MSBuild, no NuGet restore, no analyzer or
// source generator: nothing from the analyzed repository is executed, and a
// referenced assembly is only read as metadata. Types of a package that is
// not referenced stay unresolved: they are reported as "external" by the
// name written in the code, with the namespaces the file imports.
using System.Text.Json;
using System.Text.Json.Serialization;
using Microsoft.CodeAnalysis;
using Microsoft.CodeAnalysis.CSharp;
using Microsoft.CodeAnalysis.CSharp.Syntax;

const int MaxFiles = 30000;
const long MaxFileBytes = 2 << 20;

if (!(args.Length == 1 || args.Length == 3 && args[1] == "--refs" && File.Exists(args[2])) || !Directory.Exists(args[0]))
{
    Console.Error.WriteLine("uso: repoatlas-csindex <directorio-del-repo> [--refs <archivo>]");
    return 2;
}
var root = Path.GetFullPath(args[0]);
var skipDirs = new HashSet<string>(StringComparer.OrdinalIgnoreCase) { "bin", "obj", "node_modules", ".git", "packages", ".vs", "TestResults" };

var files = new List<string>();
var stack = new Stack<string>();
stack.Push(root);
while (stack.Count > 0 && files.Count < MaxFiles)
{
    var dir = stack.Pop();
    IEnumerable<string> entries;
    try { entries = Directory.EnumerateFileSystemEntries(dir); } catch { continue; }
    foreach (var e in entries)
    {
        var info = new FileInfo(e);
        if (info.Attributes.HasFlag(FileAttributes.ReparsePoint)) continue; // never follow links out of the repo
        if (info.Attributes.HasFlag(FileAttributes.Directory))
        {
            if (!skipDirs.Contains(info.Name)) stack.Push(e);
        }
        else if (e.EndsWith(".cs", StringComparison.OrdinalIgnoreCase) && info.Length <= MaxFileBytes)
        {
            files.Add(e);
        }
    }
}
files.Sort(StringComparer.Ordinal);

var parse = new CSharpParseOptions(LanguageVersion.Preview, DocumentationMode.None);
var trees = files.Select(f => CSharpSyntaxTree.ParseText(File.ReadAllText(f), parse, path: Rel(f))).ToList();

// Implicit usings of SDK-style projects (ImplicitUsings=enable), so BCL types
// such as ILogger<> or Task bind the way the real build binds them.
var implicitUsings = CSharpSyntaxTree.ParseText(
    "global using System; global using System.Collections.Generic; global using System.IO; global using System.Linq; " +
    "global using System.Net.Http; global using System.Threading; global using System.Threading.Tasks; " +
    // Microsoft.NET.Sdk.Web adds these too; harmless where ASP.NET is absent.
    "global using System.Net.Http.Json; global using Microsoft.AspNetCore.Builder; global using Microsoft.AspNetCore.Hosting; " +
    "global using Microsoft.AspNetCore.Http; global using Microsoft.AspNetCore.Routing; global using Microsoft.Extensions.Configuration; " +
    "global using Microsoft.Extensions.DependencyInjection; global using Microsoft.Extensions.Hosting; global using Microsoft.Extensions.Logging;",
    parse, path: "<implicit>");

// References: the .NET runtime this tool runs on and, when installed next to
// it, the ASP.NET Core shared framework (ILogger, IConfiguration, controllers).
var tpa = ((string?)AppContext.GetData("TRUSTED_PLATFORM_ASSEMBLIES") ?? "")
    .Split(Path.PathSeparator, StringSplitOptions.RemoveEmptyEntries)
    .Where(p => p.EndsWith(".dll", StringComparison.OrdinalIgnoreCase) && !p.Contains("CodeAnalysis", StringComparison.OrdinalIgnoreCase))
    .ToList();
var coreDir = Path.GetDirectoryName(typeof(object).Assembly.Location)!;
var aspRoot = Path.Combine(coreDir, "..", "..", "Microsoft.AspNetCore.App");
if (Directory.Exists(aspRoot))
{
    var asp = Directory.GetDirectories(aspRoot).OrderByDescending(d => d, StringComparer.Ordinal).FirstOrDefault();
    if (asp != null)
    {
        var have = new HashSet<string>(tpa.Select(Path.GetFileName)!, StringComparer.OrdinalIgnoreCase);
        tpa.AddRange(Directory.GetFiles(asp, "*.dll").Where(f => !have.Contains(Path.GetFileName(f))));
    }
}
var refs = tpa.Select(p => MetadataReference.CreateFromFile(p)).ToList();
// Package assemblies: one per file name, and never one the runtime already
// has (two copies of a type make it ambiguous, which is worse than unknown).
var pkgRefs = new List<MetadataReference>();
if (args.Length == 3)
{
    var seen = new HashSet<string>(tpa.Select(p => Path.GetFileName(p)), StringComparer.OrdinalIgnoreCase);
    foreach (var line in File.ReadLines(args[2]).Take(2000))
    {
        var p = line.Trim();
        if (p.Length == 0 || !p.EndsWith(".dll", StringComparison.OrdinalIgnoreCase) || !File.Exists(p) || !seen.Add(Path.GetFileName(p))) continue;
        try { pkgRefs.Add(MetadataReference.CreateFromFile(p)); } catch { }
    }
}
var comp = CSharpCompilation.Create("repo", trees.Append(implicitUsings), refs.Concat(pkgRefs),
    new CSharpCompilationOptions(OutputKind.DynamicallyLinkedLibrary, nullableContextOptions: NullableContextOptions.Enable));
foreach (var r in pkgRefs)
    try { if (comp.GetAssemblyOrModuleSymbol(r) is IAssemblySymbol a) Packages.Assemblies.Add(a.Name); } catch { }

// Namespaces declared by the repo itself: a using of one of them never
// points to a package.
var repoNamespaces = new HashSet<string>(StringComparer.Ordinal);
foreach (var t in trees)
    foreach (var ns in t.GetRoot().DescendantNodes().OfType<BaseNamespaceDeclarationSyntax>())
        repoNamespaces.Add(ns.Name.ToString());

var outTypes = new List<TypeOut>();
var outCalls = new List<CallOut>();
foreach (var tree in trees)
{
    var model = comp.GetSemanticModel(tree, ignoreAccessibility: true);
    var rootNode = tree.GetRoot();
    var usings = rootNode.DescendantNodes().OfType<UsingDirectiveSyntax>()
        .Where(u => u.Alias == null && u.StaticKeyword == default && u.Name != null)
        .Select(u => u.Name!.ToString())
        .Where(n => !repoNamespaces.Contains(n) && !n.StartsWith("System", StringComparison.Ordinal))
        .Distinct().ToList();

    foreach (var decl in rootNode.DescendantNodes().OfType<BaseTypeDeclarationSyntax>())
    {
        if (model.GetDeclaredSymbol(decl) is not INamedTypeSymbol sym) continue;
        var bases = new List<string>();
        for (var b = sym.BaseType; b != null && b.SpecialType != SpecialType.System_Object; b = b.BaseType)
            bases.Add(Name(b));
        bases.AddRange(sym.AllInterfaces.Select(Name));
        // Unresolved bases (DbContext from EF Core) are error types: keep their names.
        if (decl.BaseList != null)
            foreach (var bt in decl.BaseList.Types)
                if (model.GetTypeInfo(bt.Type).Type is { TypeKind: TypeKind.Error } et && !bases.Contains(et.Name))
                    bases.Add(et.Name);
        // What the type is generic over: «IRequestHandler<CancelOrderCommand,Boolean>»
        // says which message this class handles.
        var generic = new List<string>();
        for (var b = sym.BaseType; b != null && b.SpecialType != SpecialType.System_Object; b = b.BaseType)
            if (b.IsGenericType) generic.Add(Render(b));
        generic.AddRange(sym.AllInterfaces.Where(i => i.IsGenericType).Select(Render));
        outTypes.Add(new TypeOut(sym.Name, sym.ToDisplayString(), sym.TypeKind.ToString().ToLowerInvariant(),
            tree.FilePath, Line(decl), bases.Distinct().ToList(), generic.Count == 0 ? null : generic.Distinct().ToList()));
    }

    foreach (var inv in rootNode.DescendantNodes().OfType<InvocationExpressionSyntax>())
    {
        if (inv.Expression is not MemberAccessExpressionSyntax ma) continue;
        var recv = Describe(model, ma.Expression);
        // The leftmost expression of the chain: «_context» in «_context.Users.Where(…).ToListAsync()».
        ExpressionSyntax head = ma.Expression;
        while (true)
        {
            if (head is MemberAccessExpressionSyntax m) head = m.Expression;
            else if (head is InvocationExpressionSyntax i && i.Expression is MemberAccessExpressionSyntax im) head = im.Expression;
            else if (head is AwaitExpressionSyntax aw) head = aw.Expression;
            else if (head is ParenthesizedExpressionSyntax p) head = p.Expression;
            else break;
        }
        var rootRecv = ReferenceEquals(head, ma.Expression) ? null : Describe(model, head);
        // The entity a query is over: the link nearest the source typed
        // DbSet<T> or IQueryable<T> with T declared in the repo
        // («_context.Orders.Where(…)», or a local «IQueryable<Order> q»).
        string? elem = null, elemVia = null;
        for (ExpressionSyntax? link = ma.Expression; link != null;)
        {
            if (model.GetTypeInfo(link).Type is INamedTypeSymbol { IsGenericType: true } lt && QueryTypes.Contains(lt.Name)
                && lt.TypeArguments.Length > 0 && lt.TypeArguments[0] is INamedTypeSymbol ent && ent.Locations.Any(l => l.IsInSource))
            {
                elem = ent.Name;
                elemVia = lt.Name;
            }
            link = link switch
            {
                MemberAccessExpressionSyntax m => m.Expression,
                InvocationExpressionSyntax i when i.Expression is MemberAccessExpressionSyntax im => im.Expression,
                AwaitExpressionSyntax aw => aw.Expression,
                ParenthesizedExpressionSyntax p => p.Expression,
                _ => null,
            };
        }
        // The message handed to a dispatcher («mediator.Send(command)»): the
        // type of the first argument, when the repo declares it.
        string? arg0 = null;
        if (inv.ArgumentList.Arguments.Count > 0 && model.GetTypeInfo(inv.ArgumentList.Arguments[0].Expression).Type is INamedTypeSymbol at
            && at.TypeKind != TypeKind.Error && at.TypeKind != TypeKind.Delegate && InRepo(at))
            arg0 = Render(at);
        var method = model.GetSymbolInfo(inv).Symbol as IMethodSymbol
            ?? model.GetSymbolInfo(inv).CandidateSymbols.OfType<IMethodSymbol>().FirstOrDefault();
        if (recv == null && rootRecv == null) continue; // nothing known about the receiver
        var container = inv.Ancestors().OfType<BaseTypeDeclarationSyntax>().FirstOrDefault();
        outCalls.Add(new CallOut(
            tree.FilePath, Line(inv), ma.Name.Identifier.ValueText,
            recv?.Name, recv?.Full, recv?.Kind, recv?.Bases,
            rootRecv?.Name, rootRecv?.Kind, rootRecv?.Bases,
            method?.ContainingType is { } ct ? ct.ToDisplayString() : null,
            method?.IsExtensionMethod == true ? true : null,
            container != null && model.GetDeclaredSymbol(container) is INamedTypeSymbol cs ? cs.ToDisplayString() : null,
            recv?.Kind == "external" || rootRecv?.Kind == "external" ? usings : null,
            elem, elemVia, arg0));
    }
}

var doc = new IndexOut(1, files.Count, outTypes, outCalls);
var opts = new JsonSerializerOptions { DefaultIgnoreCondition = JsonIgnoreCondition.WhenWritingNull, PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower };
using (var stdout = Console.OpenStandardOutput())
    JsonSerializer.Serialize(stdout, doc, opts);
return 0;

string Rel(string f) => Path.GetRelativePath(root, f).Replace('\\', '/');
static int Line(SyntaxNode n) => n.GetLocation().GetLineSpan().StartLinePosition.Line + 1;
// Render writes a type with its arguments by simple name: «IdentifiedCommand<CancelOrderCommand,Boolean>».
static string Render(ITypeSymbol t) => t is INamedTypeSymbol { IsGenericType: true } g
    ? g.Name + "<" + string.Join(",", g.TypeArguments.Select(Render)) + ">" : t.Name;
// InRepo: the type, or one of its type arguments, is declared in the repo.
static bool InRepo(ITypeSymbol t) => t.Locations.Any(l => l.IsInSource)
    || t is INamedTypeSymbol { IsGenericType: true } g && g.TypeArguments.Any(InRepo);
static string Name(ITypeSymbol t) => t is INamedTypeSymbol { IsGenericType: true } g ? g.ConstructedFrom.Name : t.Name;

// Describe tells what an expression's type is and where it comes from: the
// repo's own source, the .NET runtime, or a package the compilation does not
// have (an error type: the name is still the one written in the code).
static TypeRef? Describe(SemanticModel model, ExpressionSyntax e)
{
    var t = model.GetTypeInfo(e).Type;
    if (t == null)
    {
        // A static call «Foo.Bar()»: the expression is a type name.
        if (model.GetSymbolInfo(e).Symbol is INamedTypeSymbol nt) t = nt;
        else return null;
    }
    if (t is IErrorTypeSymbol err)
    {
        var name = err.Name;
        if (string.IsNullOrEmpty(name) || name == "var") return null;
        return new TypeRef(name, name, "external", null);
    }
    if (t.TypeKind is TypeKind.Dynamic or TypeKind.TypeParameter) return null;
    if (t.ContainingAssembly != null && Packages.Assemblies.Contains(t.ContainingAssembly.Name) && t is INamedTypeSymbol pt)
    {
        // A type of a referenced package: its real namespace says what it is.
        var pb = new List<string>();
        for (var b = pt.BaseType; b != null && b.SpecialType != SpecialType.System_Object; b = b.BaseType) pb.Add(Name(b));
        pb.AddRange(pt.AllInterfaces.Select(Name));
        var ns = pt.ContainingNamespace is { IsGlobalNamespace: false } n ? n.ToDisplayString() + "." : "";
        return new TypeRef(Name(pt), ns + Name(pt), "external", pb.Count == 0 ? null : pb.Distinct().ToList());
    }
    var kind = t.Locations.Any(l => l.IsInSource) ? "repo" : "framework";
    List<string>? bases = null;
    if (kind == "repo" && t is INamedTypeSymbol rt)
    {
        bases = new List<string>();
        for (var b = rt.BaseType; b != null && b.SpecialType != SpecialType.System_Object; b = b.BaseType) bases.Add(Name(b));
        bases.AddRange(rt.AllInterfaces.Select(Name));
        foreach (var r in rt.DeclaringSyntaxReferences)
            if (r.GetSyntax() is BaseTypeDeclarationSyntax { BaseList: { } bl })
            {
                var m = model.Compilation.GetSemanticModel(r.SyntaxTree, true);
                foreach (var bt in bl.Types)
                    if (m.GetTypeInfo(bt.Type).Type is { TypeKind: TypeKind.Error } et) bases.Add(et.Name);
            }
        bases = bases.Distinct().ToList();
        if (bases.Count == 0) bases = null;
    }
    return new TypeRef(Name(t), t.ToDisplayString(), kind, bases);
}

static class QueryTypes
{
    static readonly HashSet<string> Names = new() { "DbSet", "IQueryable", "IOrderedQueryable", "IIncludableQueryable" };
    public static bool Contains(string n) => Names.Contains(n);
}
static class Packages { public static readonly HashSet<string> Assemblies = new(StringComparer.OrdinalIgnoreCase); }
record TypeRef(string Name, string Full, string Kind, List<string>? Bases);
record TypeOut(string Name, string Full, string Kind, string Path, int Line, List<string> Bases, List<string>? Generic);
record CallOut(string Path, int Line, string Name,
    string? Recv, string? RecvFull, string? RecvKind, List<string>? RecvBases,
    string? Root, string? RootKind, List<string>? RootBases,
    string? Owner, bool? Ext, string? In, List<string>? Usings,
    string? Elem, string? ElemVia, string? Arg0);
record IndexOut(int Version, int Files, List<TypeOut> Types, List<CallOut> Calls);
