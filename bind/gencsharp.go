// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package bind

import (
	"fmt"
	"go/constant"
	"go/types"
	"html"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

type CSharpGen struct {
	Namespace string
	LibName   string

	*Generator

	constructors map[*types.TypeName][]*types.Func
}

func (g *CSharpGen) Init() {
	g.Generator.Init()
	g.constructors = g.constructorsByType()
}

func CSharpClassName(pkg *types.Package) string {
	if pkg == nil {
		return "Universe"
	}
	return upperFirst(pkg.Name())
}

func CSharpNamespace(nsPrefix string, pkg *types.Package) string {
	nsPrefix = strings.TrimSuffix(strings.TrimSpace(nsPrefix), ".")
	cls := "Go"
	if pkg != nil {
		cls = CSharpClassName(pkg)
	}
	if nsPrefix == "" {
		return cls
	}
	return nsPrefix + "." + cls
}

func upperFirst(s string) string {
	if s == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[size:]
}

func (g *CSharpGen) csFlatType(t types.Type) string {
	if isErrorType(t) {
		return "int"
	}
	switch t := t.(type) {
	case *types.Basic:
		switch t.Kind() {
		case types.Bool, types.UntypedBool:
			return "byte"
		case types.Int8:
			return "sbyte"
		case types.Uint8:
			return "byte"
		case types.Int16:
			return "short"
		case types.Int32, types.UntypedRune:
			return "int"
		case types.Int, types.Int64, types.UntypedInt:
			return "long"
		case types.Float32:
			return "float"
		case types.Float64, types.UntypedFloat:
			return "double"
		default:
			g.errorf("unsupported basic type: %s", t)
		}
	case *types.Pointer, *types.Named:
		return "int"
	default:
		g.errorf("unsupported flat C# type: %s", t)
	}
	return "int"
}

func (g *CSharpGen) seqType(name string) string {
	return fmt.Sprintf("global::%s.%s", CSharpNamespace(g.Namespace, nil), name)
}

func (g *CSharpGen) csStructName(pkg *types.Package, name string) string {
	if name == CSharpClassName(pkg) {
		return name + "_"
	}
	return name
}

func (g *CSharpGen) csInterfaceName(pkg *types.Package, name string) string {
	if pkg == nil && name == "error" {
		return "IError"
	}
	base := upperFirst(name)
	res := base
	if !strings.HasPrefix(base, "I") {
		res = "I" + base
		if pkg != nil && pkg.Scope().Lookup(res) != nil {
			res += "_"
		}
	}
	if pkg != nil && res == CSharpClassName(pkg) {
		res += "_"
	}
	return res
}

func (g *CSharpGen) csInterfaceProxyName(pkg *types.Package, name string) string {
	proxy := "__Go_" + name + "Proxy"
	if pkg != nil && pkg.Scope().Lookup(proxy) != nil {
		proxy = "__Gobind_" + name + "Proxy"
	}
	return proxy
}

func (g *CSharpGen) csType(t types.Type) string {
	if isErrorType(t) {
		return g.seqType("IError")
	}
	switch t := t.(type) {
	case *types.Basic:
		switch t.Kind() {
		case types.Bool, types.UntypedBool:
			return "bool"
		case types.Int8:
			return "sbyte"
		case types.Uint8:
			return "byte"
		case types.Int16:
			return "short"
		case types.Int32, types.UntypedRune:
			return "int"
		case types.Int, types.Int64, types.UntypedInt:
			return "long"
		case types.Float32:
			return "float"
		case types.Float64, types.UntypedFloat:
			return "double"
		case types.String, types.UntypedString:
			return "string"
		default:
			g.errorf("unsupported basic type: %s", t)
		}
	case *types.Slice:
		if isBytesSlice(t) {
			return "byte[]"
		}
		g.errorf("unsupported slice type: %s", t)
	case *types.Pointer:
		if named, ok := t.Elem().(*types.Named); ok {
			return g.csType(named)
		}
		g.errorf("unsupported pointer type: %s", t)
	case *types.Named:
		obj := t.Obj()
		pkg := obj.Pkg()
		if !isErrorType(t) && !g.validPkg(pkg) {
			g.errorf("type %s is in package %s, which is not bound", obj.Name(), pkg)
			return "object"
		}
		ns := CSharpNamespace(g.Namespace, pkg)
		switch t.Underlying().(type) {
		case *types.Struct:
			return fmt.Sprintf("global::%s.%s", ns, g.csStructName(pkg, obj.Name()))
		case *types.Interface:
			return fmt.Sprintf("global::%s.%s", ns, g.csInterfaceName(pkg, obj.Name()))
		default:
			g.errorf("unsupported named type: %s", t)
		}
	default:
		g.errorf("unsupported type: %s", t)
	}
	return "object"
}

func (g *CSharpGen) csParamName(params *types.Tuple, pos int) string {
	name := basicParamName(params, pos)
	if csharpKeywords[name] {
		return "@" + name
	}
	return name
}

func (g *CSharpGen) csMemberName(enclosingClass, name string) string {
	if name == enclosingClass {
		return name + "_"
	}
	return name
}

func (g *CSharpGen) xmlDoc(doc string) {
	doc = strings.TrimSpace(doc)
	if doc == "" {
		return
	}
	g.Printf("/// <summary>\n")
	for _, line := range strings.Split(doc, "\n") {
		g.Printf("/// %s\n", html.EscapeString(line))
	}
	g.Printf("/// </summary>\n")
}

func (g *CSharpGen) GenCSharp() error {
	ns := CSharpNamespace(g.Namespace, g.Pkg)
	g.Printf(gobindPreamble)
	g.Printf("#nullable disable\n")
	g.Printf("#pragma warning disable CS0108, CS0114, CS8981\n\n")
	g.Printf("namespace %s;\n\n", ns)

	if g.Pkg == nil {
		g.genRegisterCallbacks()
	} else {
		g.genPackageClass()
		for _, s := range g.structs {
			g.genStructCSharp(s)
		}
		for _, iface := range g.interfaces {
			g.genInterfaceCSharp(iface)
		}
		g.genNativeClass()
		g.genCallbacksClass()
	}

	if len(g.err) > 0 {
		return g.err
	}
	return nil
}

func (g *CSharpGen) nativeClassName() string {
	return fmt.Sprintf("__Gobind_%s_Native", g.pkgPrefix)
}

func csCallbacksClassName(pkg *types.Package) string {
	return fmt.Sprintf("__Gobind_%s_Callbacks", pkgPrefix(pkg))
}

func (g *CSharpGen) genRegisterCallbacks() {
	g.Printf("internal static partial class GoSeq\n{\n")
	g.Indent()
	g.Printf("static partial void RegisterCallbacks()\n{\n")
	g.Indent()
	for _, pkg := range g.AllPkg {
		for _, iface := range g.allIntf {
			if iface.obj.Pkg() == pkg && len(g.flatCallbackMethods(iface)) > 0 {
				g.Printf("global::%s.%s.Register();\n", CSharpNamespace(g.Namespace, pkg), csCallbacksClassName(pkg))
				break
			}
		}
	}
	g.Outdent()
	g.Printf("}\n")
	g.Outdent()
	g.Printf("}\n")
}

func (g *CSharpGen) genPackageClass() {
	clsName := CSharpClassName(g.Pkg)
	g.Printf("public static unsafe partial class %s\n{\n", clsName)
	g.Indent()

	for _, c := range g.constants {
		g.genConstCSharp(clsName, c)
	}
	if len(g.constants) > 0 && (len(g.vars) > 0 || len(g.funcs) > 0) {
		g.Printf("\n")
	}

	for _, v := range g.vars {
		g.genVarCSharp(clsName, v)
	}

	for _, f := range g.funcs {
		if !g.isFlatSigSupported(f.Type()) {
			continue
		}
		g.xmlDoc(g.docs[f.Name()].Doc())
		mName := g.csMemberName(clsName, f.Name())
		g.genCSharpMethod("public static", mName, fmt.Sprintf("gobind_proxy%s__%s", g.pkgPrefix, f.Name()), f.Type().(*types.Signature), false)
	}

	g.Outdent()
	g.Printf("}\n\n")
}

func (g *CSharpGen) genConstCSharp(enclosingCls string, o *types.Const) {
	b, ok := o.Type().(*types.Basic)
	if !ok || !g.isFlatSupported(o.Type()) {
		return
	}
	csT := g.csType(o.Type())
	name := g.csMemberName(enclosingCls, o.Name())
	var val string
	switch b.Kind() {
	case types.Bool, types.UntypedBool:
		if constant.BoolVal(o.Val()) {
			val = "true"
		} else {
			val = "false"
		}
	case types.String, types.UntypedString:
		val = csharpStringLiteral(constant.StringVal(o.Val()))
	case types.Int8:
		i, exact := constant.Int64Val(o.Val())
		if !exact {
			g.errorf("const value %s for %s cannot be represented as %s", o.Val(), o.Name(), csT)
			return
		}
		val = strconv.FormatInt(i, 10)
	case types.Uint8:
		u, exact := constant.Uint64Val(o.Val())
		if !exact {
			g.errorf("const value %s for %s cannot be represented as %s", o.Val(), o.Name(), csT)
			return
		}
		val = strconv.FormatUint(u, 10)
	case types.Int16:
		i, exact := constant.Int64Val(o.Val())
		if !exact {
			g.errorf("const value %s for %s cannot be represented as %s", o.Val(), o.Name(), csT)
			return
		}
		val = strconv.FormatInt(i, 10)
	case types.Int32, types.UntypedRune:
		i, exact := constant.Int64Val(o.Val())
		if !exact {
			g.errorf("const value %s for %s cannot be represented as %s", o.Val(), o.Name(), csT)
			return
		}
		if i == math.MinInt32 {
			val = "int.MinValue"
		} else {
			val = strconv.FormatInt(i, 10)
		}
	case types.Int, types.Int64, types.UntypedInt:
		i, exact := constant.Int64Val(o.Val())
		if !exact {
			g.errorf("const value %s for %s cannot be represented as %s", o.Val(), o.Name(), csT)
			return
		}
		if i == math.MinInt64 {
			val = "long.MinValue"
		} else {
			val = fmt.Sprintf("%dL", i)
		}
	case types.Float32:
		f, _ := constant.Float32Val(o.Val())
		if math.IsInf(float64(f), 0) || math.IsNaN(float64(f)) {
			g.errorf("const value %s for %s cannot be represented as %s", o.Val(), o.Name(), csT)
			return
		}
		val = strconv.FormatFloat(float64(f), 'g', -1, 32) + "f"
	case types.Float64, types.UntypedFloat:
		f, _ := constant.Float64Val(o.Val())
		if math.IsInf(f, 0) || math.IsNaN(f) || math.Abs(f) > math.MaxFloat64 {
			g.errorf("const value %s for %s cannot be represented as %s", o.Val(), o.Name(), csT)
			return
		}
		val = strconv.FormatFloat(f, 'g', -1, 64) + "d"
	default:
		return
	}
	g.xmlDoc(g.docs[o.Name()].Doc())
	g.Printf("public const %s %s = %s;\n", csT, name, val)
}

func csharpStringLiteral(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, u := range utf16.Encode([]rune(s)) {
		switch u {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case 0:
			b.WriteString(`\0`)
		default:
			if u >= 0x20 && u <= 0x7e {
				b.WriteByte(byte(u))
			} else {
				fmt.Fprintf(&b, `\u%04x`, u)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func (g *CSharpGen) genVarCSharp(enclosingCls string, v *types.Var) {
	if !g.isFlatSupported(v.Type()) {
		return
	}
	g.xmlDoc(g.docs[v.Name()].Doc())
	propName := g.csMemberName(enclosingCls, v.Name())
	g.genProperty(propName, v.Type(), fmt.Sprintf("gobind_var_get%s_%s", g.pkgPrefix, v.Name()), fmt.Sprintf("gobind_var_set%s_%s", g.pkgPrefix, v.Name()), true)
}

func (g *CSharpGen) genStructCSharp(s structInfo) {
	sName := s.obj.Name()
	csName := g.csStructName(g.Pkg, sName)
	doc := g.docs[sName]
	fields := exportedFields(s.t)
	methods := exportedMethodSet(types.NewPointer(s.obj.Type()))

	var impls []string
	impls = append(impls, "global::System.IDisposable", g.seqType("IGoRef"))
	pT := types.NewPointer(s.obj.Type())
	for _, iface := range g.allIntf {
		if types.AssignableTo(pT, iface.obj.Type()) && g.canStructImplementInterface(csName, iface) {
			impls = append(impls, g.csType(iface.obj.Type()))
		}
	}
	implementsError := types.AssignableTo(pT, types.Universe.Lookup("error").Type())
	if implementsError {
		impls = append(impls, g.seqType("IError"))
	}

	g.xmlDoc(doc.Doc())
	g.Printf("public sealed unsafe partial class %s : %s\n{\n", csName, strings.Join(impls, ", "))
	g.Indent()
	g.Printf("internal readonly %s _handle;\n\n", g.seqType("GoRefHandle"))
	g.Printf("internal %s(%s handle)\n{\n", csName, g.seqType("GoRefHandle"))
	g.Indent()
	g.Printf("_handle = handle;\n")
	g.Outdent()
	g.Printf("}\n\n")
	g.Printf("%s %s.Handle => _handle;\n\n", g.seqType("GoRefHandle"), g.seqType("IGoRef"))

	hasZeroArgDispose := false
	hasStringer := false
	hasZeroArgToString := false
	for _, m := range methods {
		if !g.isFlatSigSupported(m.Type()) {
			continue
		}
		sig := m.Type().(*types.Signature)
		if m.Name() == "Dispose" && sig.Params().Len() == 0 {
			hasZeroArgDispose = true
		}
		if m.Name() == "String" && sig.Params().Len() == 0 && sig.Results().Len() == 1 && isStringType(sig.Results().At(0).Type()) {
			hasStringer = true
		}
		if m.Name() == "ToString" && sig.Params().Len() == 0 {
			hasZeroArgToString = true
		}
	}
	if hasZeroArgDispose {
		g.Printf("void global::System.IDisposable.Dispose() => _handle.Dispose();\n\n")
	} else {
		g.Printf("public void Dispose() => _handle.Dispose();\n\n")
	}

	cons := g.constructors[s.obj]
	emittedCons := 0
	seenConsSigs := make(map[string]bool)
	for _, f := range cons {
		if !g.isFlatSigSupported(f.Type()) {
			continue
		}
		sig := f.Type().(*types.Signature)
		params := sig.Params()
		var keyParts []string
		for i := 0; i < params.Len(); i++ {
			keyParts = append(keyParts, g.csType(params.At(i).Type()))
		}
		sigKey := strings.Join(keyParts, ",")
		if seenConsSigs[sigKey] {
			continue
		}
		seenConsSigs[sigKey] = true
		emittedCons++
		g.genConstructorCSharp(csName, f)
	}
	if emittedCons == 0 {
		g.Printf("public %s()\n{\n", csName)
		g.Indent()
		g.Printf("_handle = new %s(%s.gobind_new_%s_%s());\n", g.seqType("GoRefHandle"), g.nativeClassName(), g.pkgPrefix, sName)
		g.Outdent()
		g.Printf("}\n\n")
	}

	for _, f := range fields {
		if !g.isFlatSupported(f.Type()) {
			continue
		}
		g.xmlDoc(doc.Member(f.Name()))
		propName := g.csMemberName(csName, f.Name())
		g.genProperty(
			propName,
			f.Type(),
			fmt.Sprintf("gobind_proxy%s_%s_%s_Get", g.pkgPrefix, sName, f.Name()),
			fmt.Sprintf("gobind_proxy%s_%s_%s_Set", g.pkgPrefix, sName, f.Name()),
			false,
		)
	}

	for _, m := range methods {
		if !g.isFlatSigSupported(m.Type()) {
			continue
		}
		g.xmlDoc(doc.Member(m.Name()))
		mName := g.csMemberName(csName, m.Name())
		mods := "public"
		sig := m.Type().(*types.Signature)
		if mName == "ToString" && sig.Params().Len() == 0 && sig.Results().Len() == 1 && isStringType(sig.Results().At(0).Type()) {
			mods = "public override"
		}
		g.genCSharpMethod(mods, mName, fmt.Sprintf("gobind_proxy%s_%s_%s", g.pkgPrefix, sName, m.Name()), sig, true)
	}

	if implementsError && csName == "Error" {
		g.Printf("string %s.Error() => Error_();\n\n", g.seqType("IError"))
	}
	if hasStringer && !hasZeroArgToString && csName != "String" {
		g.Printf("public override string ToString() => String();\n\n")
	}

	g.Printf("internal static %s FromRefNum(int refnum)\n{\n", csName)
	g.Indent()
	g.Printf("if (refnum == %s.NullRefNum)\n{\n\treturn null;\n}\n", g.seqType("GoSeq"))
	g.Printf("return new %s(new %s(refnum));\n", csName, g.seqType("GoRefHandle"))
	g.Outdent()
	g.Printf("}\n")

	g.Outdent()
	g.Printf("}\n\n")
}

func (g *CSharpGen) canStructImplementInterface(csStructName string, iface interfaceInfo) bool {
	for _, m := range iface.summary.callable {
		if !g.isFlatSigSupported(m.Type()) {
			return false
		}
		if m.Name() == csStructName {
			return false
		}
	}
	return true
}

func (g *CSharpGen) genConstructorCSharp(csName string, f *types.Func) {
	g.xmlDoc(g.docs[f.Name()].Doc())
	sig := f.Type().(*types.Signature)
	res := sig.Results()

	g.Printf("public %s(", csName)
	params := g.genCSharpParams(sig.Params())
	g.Printf(")\n{\n")
	g.Indent()

	callArgs, fixedVars := g.genMarshalArgs(false, params...)
	for _, fv := range fixedVars {
		g.Printf("fixed (byte* %s = %s)\n{\n", fv.ptrVar, fv.argName)
		g.Indent()
	}

	nativeSym := fmt.Sprintf("%s.gobind_proxy%s__%s", g.nativeClassName(), g.pkgPrefix, f.Name())
	if res.Len() == 1 {
		g.Printf("int __res = %s(%s);\n", nativeSym, strings.Join(callArgs, ", "))
		g.Printf("_handle = new %s(__res);\n", g.seqType("GoRefHandle"))
	} else {
		g.Printf("int __err;\n")
		callArgs = append(callArgs, "&__err")
		g.Printf("int __res = %s(%s);\n", nativeSym, strings.Join(callArgs, ", "))
		g.Printf("if (__err != %s.NullRefNum)\n{\n", g.seqType("GoSeq"))
		g.Indent()
		g.Printf("%s.DiscardRefNum(__res);\n", g.seqType("GoSeq"))
		g.Printf("throw %s.FromErrorRef(__err);\n", g.seqType("GoSeq"))
		g.Outdent()
		g.Printf("}\n")
		g.Printf("_handle = new %s(__res);\n", g.seqType("GoRefHandle"))
	}

	for range fixedVars {
		g.Outdent()
		g.Printf("}\n")
	}
	g.Outdent()
	g.Printf("}\n\n")
}

func (g *CSharpGen) genProperty(propName string, t types.Type, getSym, setSym string, isStatic bool) {
	mods := "public"
	if isStatic {
		mods = "public static"
	}
	csT := g.csType(t)
	g.Printf("%s %s %s\n{\n", mods, csT, propName)
	g.Indent()

	g.Printf("get\n{\n")
	g.Indent()
	var getArgs []string
	if !isStatic {
		g.Printf("int __self = _handle.IncRefNum();\n")
		getArgs = append(getArgs, "__self")
	}
	nativeGet := fmt.Sprintf("%s.%s", g.nativeClassName(), getSym)
	if isBufferType(t) {
		g.Printf("void* __r0_ptr;\n")
		g.Printf("int __r0_len;\n")
		getArgs = append(getArgs, "&__r0_ptr", "&__r0_len")
		g.Printf("%s(%s);\n", nativeGet, strings.Join(getArgs, ", "))
		if isStringType(t) {
			g.Printf("return %s.TakeString(__r0_ptr, __r0_len);\n", g.seqType("GoSeq"))
		} else {
			g.Printf("return %s.TakeBytes(__r0_ptr, __r0_len);\n", g.seqType("GoSeq"))
		}
	} else {
		g.Printf("%s __r0 = %s(%s);\n", g.csFlatType(t), nativeGet, strings.Join(getArgs, ", "))
		g.Printf("return %s;\n", g.unmarshalScalar("__r0", t))
	}
	g.Outdent()
	g.Printf("}\n")

	g.Printf("set\n{\n")
	g.Indent()
	setArgs, _ := g.genMarshalArgs(!isStatic, csParam{name: "value", typ: t, copyBytes: true})
	g.Printf("%s.%s(%s);\n", g.nativeClassName(), setSym, strings.Join(setArgs, ", "))
	g.Outdent()
	g.Printf("}\n")

	g.Outdent()
	g.Printf("}\n\n")
}

type csParam struct {
	name      string
	typ       types.Type
	copyBytes bool
}

func (g *CSharpGen) genCSharpParams(params *types.Tuple) []csParam {
	args := make([]csParam, params.Len())
	for i := range args {
		if i > 0 {
			g.Printf(", ")
		}
		args[i] = csParam{name: g.csParamName(params, i), typ: params.At(i).Type()}
		g.Printf("%s %s", g.csType(args[i].typ), args[i].name)
	}
	return args
}

type fixedSliceVar struct {
	ptrVar  string
	argName string
}

func (g *CSharpGen) genMarshalArgs(hasSelf bool, params ...csParam) ([]string, []fixedSliceVar) {
	var callArgs, prepare, release []string
	var fixedVars []fixedSliceVar
	seq := g.seqType("GoSeq")
	ref := func(name, expr string) {
		if len(release) == 0 {
			g.Printf("int %s = %s;\n", name, expr)
		} else {
			g.Printf("int %s = %s.NullRefNum;\n", name, seq)
			prepare = append(prepare, fmt.Sprintf("%s = %s;", name, expr))
		}
		release = append(release, fmt.Sprintf("%s.DiscardRefNum(%s);", seq, name))
		callArgs = append(callArgs, name)
	}
	if hasSelf {
		ref("__self", "_handle.IncRefNum()")
	}
	for i, param := range params {
		name := fmt.Sprintf("__p%d", i)
		t := param.typ
		switch {
		case isBytesSlice(t) && !param.copyBytes:
			fixedVars = append(fixedVars, fixedSliceVar{ptrVar: name + "_ptr", argName: param.name})
			callArgs = append(callArgs, name+"_ptr", param.name+"?.Length ?? 0")
		case isBufferType(t):
			alloc := "AllocString"
			if isBytesSlice(t) {
				alloc = "AllocBytes"
			}
			ptr, length := name+"_ptr", name+"_len"
			if len(release) == 0 {
				g.Printf("%s.%s(%s, out void* %s, out int %s);\n", seq, alloc, param.name, ptr, length)
			} else {
				g.Printf("void* %s = null;\nint %s;\n", ptr, length)
				prepare = append(prepare, fmt.Sprintf("%s.%s(%s, out %s, out %s);", seq, alloc, param.name, ptr, length))
			}
			release = append(release, fmt.Sprintf("if (%s != null) %s.gobind_free(%s);", ptr, g.seqType("__GobindUniverseNative"), ptr))
			callArgs = append(callArgs, ptr, length)
		case isRefOrPointerType(t):
			ref(name, g.marshalScalar(param.name, t))
		default:
			callArgs = append(callArgs, g.marshalScalar(param.name, t))
		}
	}
	if len(prepare) > 0 {
		g.Printf("try\n{\n")
		g.Indent()
		for _, line := range prepare {
			g.Printf("%s\n", line)
		}
		g.Outdent()
		g.Printf("}\ncatch\n{\n")
		g.Indent()
		for i := len(release) - 1; i >= 0; i-- {
			g.Printf("%s\n", release[i])
		}
		g.Printf("throw;\n")
		g.Outdent()
		g.Printf("}\n")
	}
	return callArgs, fixedVars
}

func (g *CSharpGen) marshalScalar(expr string, t types.Type) string {
	if isBoolType(t) {
		return fmt.Sprintf("(%s ? (byte)1 : (byte)0)", expr)
	}
	if isRefOrPointerType(t) {
		return fmt.Sprintf("%s.ToRefNum(%s)", g.seqType("GoSeq"), expr)
	}
	return expr
}

func (g *CSharpGen) unmarshalScalar(expr string, t types.Type) string {
	if isBoolType(t) {
		return fmt.Sprintf("(%s != 0)", expr)
	}
	if isErrorType(t) {
		return fmt.Sprintf("%s.FromRefNum(%s)", g.seqType("__Go_errorProxy"), expr)
	}
	switch t := t.(type) {
	case *types.Pointer:
		if named, ok := t.Elem().(*types.Named); ok {
			return g.unmarshalScalar(expr, named)
		}
	case *types.Named:
		obj := t.Obj()
		pkg := obj.Pkg()
		ns := CSharpNamespace(g.Namespace, pkg)
		switch t.Underlying().(type) {
		case *types.Struct:
			return fmt.Sprintf("global::%s.%s.FromRefNum(%s)", ns, g.csStructName(pkg, obj.Name()), expr)
		case *types.Interface:
			return fmt.Sprintf("global::%s.%s.FromRefNum(%s)", ns, g.csInterfaceProxyName(pkg, obj.Name()), expr)
		}
	}
	return expr
}

func (g *CSharpGen) csMethodReturnType(res *types.Tuple) string {
	switch res.Len() {
	case 0:
		return "void"
	case 1:
		if isErrorType(res.At(0).Type()) {
			return "void"
		}
		return g.csType(res.At(0).Type())
	case 2:
		return g.csType(res.At(0).Type())
	}
	return "void"
}

func (g *CSharpGen) genCSharpMethod(mods, methodName, csSym string, sig *types.Signature, hasSelf bool) {
	res := sig.Results()
	retType := g.csMethodReturnType(res)

	g.Printf("%s %s %s(", mods, retType, methodName)
	params := g.genCSharpParams(sig.Params())
	g.Printf(")\n{\n")
	g.Indent()

	callArgs, fixedVars := g.genMarshalArgs(hasSelf, params...)
	nativeCall := fmt.Sprintf("%s.%s", g.nativeClassName(), csSym)

	switch res.Len() {
	case 0:
		for _, fv := range fixedVars {
			g.Printf("fixed (byte* %s = %s)\n{\n", fv.ptrVar, fv.argName)
			g.Indent()
		}
		g.Printf("%s(%s);\n", nativeCall, strings.Join(callArgs, ", "))
		for range fixedVars {
			g.Outdent()
			g.Printf("}\n")
		}
	case 1:
		t0 := res.At(0).Type()
		if isErrorType(t0) {
			g.Printf("int __err;\n")
			for _, fv := range fixedVars {
				g.Printf("fixed (byte* %s = %s)\n{\n", fv.ptrVar, fv.argName)
				g.Indent()
			}
			g.Printf("__err = %s(%s);\n", nativeCall, strings.Join(callArgs, ", "))
			for range fixedVars {
				g.Outdent()
				g.Printf("}\n")
			}
			g.Printf("if (__err != %s.NullRefNum)\n{\n\tthrow %s.FromErrorRef(__err);\n}\n", g.seqType("GoSeq"), g.seqType("GoSeq"))
		} else if isBufferType(t0) {
			g.Printf("void* __r0_ptr;\n")
			g.Printf("int __r0_len;\n")
			callArgs = append(callArgs, "&__r0_ptr", "&__r0_len")
			for _, fv := range fixedVars {
				g.Printf("fixed (byte* %s = %s)\n{\n", fv.ptrVar, fv.argName)
				g.Indent()
			}
			g.Printf("%s(%s);\n", nativeCall, strings.Join(callArgs, ", "))
			for range fixedVars {
				g.Outdent()
				g.Printf("}\n")
			}
			if isStringType(t0) {
				g.Printf("return %s.TakeString(__r0_ptr, __r0_len);\n", g.seqType("GoSeq"))
			} else {
				g.Printf("return %s.TakeBytes(__r0_ptr, __r0_len);\n", g.seqType("GoSeq"))
			}
		} else {
			g.Printf("%s __r0;\n", g.csFlatType(t0))
			for _, fv := range fixedVars {
				g.Printf("fixed (byte* %s = %s)\n{\n", fv.ptrVar, fv.argName)
				g.Indent()
			}
			g.Printf("__r0 = %s(%s);\n", nativeCall, strings.Join(callArgs, ", "))
			for range fixedVars {
				g.Outdent()
				g.Printf("}\n")
			}
			g.Printf("return %s;\n", g.unmarshalScalar("__r0", t0))
		}
	case 2:
		t0 := res.At(0).Type()
		g.Printf("int __err;\n")
		if isBufferType(t0) {
			g.Printf("void* __r0_ptr;\n")
			g.Printf("int __r0_len;\n")
			callArgs = append(callArgs, "&__r0_ptr", "&__r0_len", "&__err")
			for _, fv := range fixedVars {
				g.Printf("fixed (byte* %s = %s)\n{\n", fv.ptrVar, fv.argName)
				g.Indent()
			}
			g.Printf("%s(%s);\n", nativeCall, strings.Join(callArgs, ", "))
			for range fixedVars {
				g.Outdent()
				g.Printf("}\n")
			}
			var takeMethod string
			if isStringType(t0) {
				takeMethod = "TakeString"
			} else {
				takeMethod = "TakeBytes"
			}
			g.Printf("%s __ret = %s.%s(__r0_ptr, __r0_len);\n", g.csType(t0), g.seqType("GoSeq"), takeMethod)
			g.Printf("if (__err != %s.NullRefNum)\n{\n\tthrow %s.FromErrorRef(__err);\n}\n", g.seqType("GoSeq"), g.seqType("GoSeq"))
			g.Printf("return __ret;\n")
		} else {
			g.Printf("%s __r0;\n", g.csFlatType(t0))
			callArgs = append(callArgs, "&__err")
			for _, fv := range fixedVars {
				g.Printf("fixed (byte* %s = %s)\n{\n", fv.ptrVar, fv.argName)
				g.Indent()
			}
			g.Printf("__r0 = %s(%s);\n", nativeCall, strings.Join(callArgs, ", "))
			for range fixedVars {
				g.Outdent()
				g.Printf("}\n")
			}
			g.Printf("if (__err != %s.NullRefNum)\n{\n", g.seqType("GoSeq"))
			g.Indent()
			if isRefOrPointerType(t0) {
				g.Printf("%s.DiscardRefNum(__r0);\n", g.seqType("GoSeq"))
			}
			g.Printf("throw %s.FromErrorRef(__err);\n", g.seqType("GoSeq"))
			g.Outdent()
			g.Printf("}\n")
			g.Printf("return %s;\n", g.unmarshalScalar("__r0", t0))
		}
	}

	g.Outdent()
	g.Printf("}\n\n")
}

func (g *CSharpGen) genInterfaceCSharp(iface interfaceInfo) {
	iName := iface.obj.Name()
	csIface := g.csInterfaceName(g.Pkg, iName)
	proxyCls := g.csInterfaceProxyName(g.Pkg, iName)
	doc := g.docs[iName]

	var exts []string
	inheritedMethods := make(map[string]bool)
	numM := iface.t.NumMethods()
	for _, other := range g.allIntf {
		if other.t.NumMethods() < numM && types.AssignableTo(iface.t, other.t) && g.isInterfaceFullySupported(other) {
			exts = append(exts, g.csType(other.obj.Type()))
			for _, om := range other.summary.callable {
				inheritedMethods[om.Name()] = true
			}
		}
	}

	g.xmlDoc(doc.Doc())
	g.Printf("public partial interface %s", csIface)
	if len(exts) > 0 {
		g.Printf(" : %s", strings.Join(exts, ", "))
	}
	g.Printf("\n{\n")
	g.Indent()
	for _, m := range iface.summary.callable {
		if !g.isFlatSigSupported(m.Type()) || inheritedMethods[m.Name()] {
			continue
		}
		g.xmlDoc(doc.Member(m.Name()))
		sig := m.Type().(*types.Signature)
		g.Printf("%s %s(", g.csMethodReturnType(sig.Results()), m.Name())
		g.genCSharpParams(sig.Params())
		g.Printf(");\n")
	}
	g.Outdent()
	g.Printf("}\n\n")

	g.Printf("internal sealed unsafe partial class %s : %s, global::System.IDisposable, %s\n{\n", proxyCls, csIface, g.seqType("IGoRef"))
	g.Indent()
	g.Printf("internal readonly %s _handle;\n\n", g.seqType("GoRefHandle"))
	g.Printf("internal %s(%s handle)\n{\n", proxyCls, g.seqType("GoRefHandle"))
	g.Indent()
	g.Printf("_handle = handle;\n")
	g.Outdent()
	g.Printf("}\n\n")
	g.Printf("%s %s.Handle => _handle;\n\n", g.seqType("GoRefHandle"), g.seqType("IGoRef"))

	hasZeroArgDispose := false
	for _, m := range iface.summary.callable {
		if !g.isFlatSigSupported(m.Type()) {
			continue
		}
		if m.Name() == "Dispose" && m.Type().(*types.Signature).Params().Len() == 0 {
			hasZeroArgDispose = true
		}
	}
	if hasZeroArgDispose {
		g.Printf("void global::System.IDisposable.Dispose() => _handle.Dispose();\n\n")
	} else {
		g.Printf("public void Dispose() => _handle.Dispose();\n\n")
	}

	for _, m := range iface.summary.callable {
		if !g.isFlatSigSupported(m.Type()) {
			continue
		}
		g.genCSharpMethod("public", m.Name(), fmt.Sprintf("gobind_proxy%s_%s_%s", g.pkgPrefix, iName, m.Name()), m.Type().(*types.Signature), true)
	}

	g.Printf("internal static %s FromRefNum(int refnum)\n{\n", csIface)
	g.Indent()
	g.Printf("if (refnum == %s.NullRefNum)\n{\n\treturn null;\n}\n", g.seqType("GoSeq"))
	g.Printf("if (refnum > 0)\n{\n\treturn (%s)%s.GetForeignObject(refnum);\n}\n", csIface, g.seqType("GoSeq"))
	g.Printf("return new %s(new %s(refnum));\n", proxyCls, g.seqType("GoRefHandle"))
	g.Outdent()
	g.Printf("}\n")

	g.Outdent()
	g.Printf("}\n\n")
}

func (g *CSharpGen) isInterfaceFullySupported(iface interfaceInfo) bool {
	for _, m := range iface.summary.callable {
		if !g.isFlatSigSupported(m.Type()) {
			return false
		}
	}
	return true
}

func (g *CSharpGen) genNativeClass() {
	for _, iface := range g.interfaces {
		methods := g.flatCallbackMethods(iface)
		if len(methods) == 0 {
			continue
		}
		g.Printf("[global::System.Runtime.InteropServices.StructLayout(global::System.Runtime.InteropServices.LayoutKind.Sequential)]\n")
		g.Printf("internal unsafe struct __Gobind_VTable_%s_%s\n{\n", g.pkgPrefix, iface.obj.Name())
		g.Indent()
		for _, m := range methods {
			g.Printf("public %s fn_%s;\n", g.csFuncPtrType(m.Type().(*types.Signature)), m.Name())
		}
		g.Outdent()
		g.Printf("}\n\n")
	}

	g.Printf("internal static unsafe partial class %s\n{\n", g.nativeClassName())
	g.Indent()
	g.Printf("private const string LibraryName = %q;\n\n", g.LibName)

	for _, f := range g.funcs {
		if !g.isFlatSigSupported(f.Type()) {
			continue
		}
		g.genLibraryImportSig(fmt.Sprintf("gobind_proxy%s__%s", g.pkgPrefix, f.Name()), f.Type().(*types.Signature), false)
	}

	for _, s := range g.structs {
		sName := s.obj.Name()
		g.Printf("[global::System.Runtime.InteropServices.LibraryImport(LibraryName)]\n")
		g.Printf("internal static partial int gobind_new_%s_%s();\n\n", g.pkgPrefix, sName)

		for _, f := range exportedFields(s.t) {
			if !g.isFlatSupported(f.Type()) {
				continue
			}
			g.genLibraryImportGetter(fmt.Sprintf("gobind_proxy%s_%s_%s_Get", g.pkgPrefix, sName, f.Name()), f.Type(), true)
			g.genLibraryImportSetter(fmt.Sprintf("gobind_proxy%s_%s_%s_Set", g.pkgPrefix, sName, f.Name()), f.Type(), true)
		}

		for _, m := range exportedMethodSet(types.NewPointer(s.obj.Type())) {
			if !g.isFlatSigSupported(m.Type()) {
				continue
			}
			g.genLibraryImportSig(fmt.Sprintf("gobind_proxy%s_%s_%s", g.pkgPrefix, sName, m.Name()), m.Type().(*types.Signature), true)
		}
	}

	for _, v := range g.vars {
		if !g.isFlatSupported(v.Type()) {
			continue
		}
		g.genLibraryImportGetter(fmt.Sprintf("gobind_var_get%s_%s", g.pkgPrefix, v.Name()), v.Type(), false)
		g.genLibraryImportSetter(fmt.Sprintf("gobind_var_set%s_%s", g.pkgPrefix, v.Name()), v.Type(), false)
	}

	for _, iface := range g.interfaces {
		iName := iface.obj.Name()
		for _, m := range iface.summary.callable {
			if !g.isFlatSigSupported(m.Type()) {
				continue
			}
			g.genLibraryImportSig(fmt.Sprintf("gobind_proxy%s_%s_%s", g.pkgPrefix, iName, m.Name()), m.Type().(*types.Signature), true)
		}
		if len(g.flatCallbackMethods(iface)) > 0 {
			vtType := fmt.Sprintf("__Gobind_VTable_%s_%s", g.pkgPrefix, iName)
			g.Printf("[global::System.Runtime.InteropServices.LibraryImport(LibraryName)]\n")
			g.Printf("internal static partial void gobind_register_%s_%s(%s* vtable);\n\n", g.pkgPrefix, iName, vtType)
		}
	}

	g.Outdent()
	g.Printf("}\n\n")
}

func (g *CSharpGen) csFuncPtrType(sig *types.Signature) string {
	params := sig.Params()
	res := sig.Results()
	var parts []string
	parts = append(parts, "int")
	parts = append(parts, g.csFlatParamTypes(params)...)
	parts = append(parts, g.csFlatOutParamTypes(res)...)
	parts = append(parts, g.csFlatReturnType(res))
	return fmt.Sprintf("delegate* unmanaged[Cdecl]<%s>", strings.Join(parts, ", "))
}

func (g *CSharpGen) csFlatReturnType(res *types.Tuple) string {
	switch res.Len() {
	case 0:
		return "void"
	case 1:
		t0 := res.At(0).Type()
		if isBufferType(t0) {
			return "void"
		}
		return g.csFlatType(t0)
	case 2:
		t0 := res.At(0).Type()
		if isBufferType(t0) {
			return "void"
		}
		return g.csFlatType(t0)
	}
	return "void"
}

func (g *CSharpGen) csFlatParamTypes(params *types.Tuple) []string {
	var out []string
	for i := 0; i < params.Len(); i++ {
		t := params.At(i).Type()
		if isBufferType(t) {
			out = append(out, "void*", "int")
		} else {
			out = append(out, g.csFlatType(t))
		}
	}
	return out
}

func (g *CSharpGen) csFlatOutParamTypes(res *types.Tuple) []string {
	var out []string
	switch res.Len() {
	case 1:
		if isBufferType(res.At(0).Type()) {
			out = append(out, "void**", "int*")
		}
	case 2:
		if isBufferType(res.At(0).Type()) {
			out = append(out, "void**", "int*")
		}
		out = append(out, "int*")
	}
	return out
}

func (g *CSharpGen) csFlatNamedParams(params *types.Tuple) []string {
	var out []string
	for i := 0; i < params.Len(); i++ {
		t := params.At(i).Type()
		if isBufferType(t) {
			out = append(out, fmt.Sprintf("void* p%d_ptr", i), fmt.Sprintf("int p%d_len", i))
		} else {
			out = append(out, fmt.Sprintf("%s p%d", g.csFlatType(t), i))
		}
	}
	return out
}

func (g *CSharpGen) csFlatNamedOutParams(res *types.Tuple) []string {
	var out []string
	switch res.Len() {
	case 1:
		if isBufferType(res.At(0).Type()) {
			out = append(out, "void** out_ptr", "int* out_len")
		}
	case 2:
		if isBufferType(res.At(0).Type()) {
			out = append(out, "void** out_ptr", "int* out_len")
		}
		out = append(out, "int* out_err")
	}
	return out
}

func (g *CSharpGen) genLibraryImportSig(sym string, sig *types.Signature, hasSelf bool) {
	params := sig.Params()
	res := sig.Results()
	var args []string
	if hasSelf {
		args = append(args, "int refnum")
	}
	args = append(args, g.csFlatNamedParams(params)...)
	args = append(args, g.csFlatNamedOutParams(res)...)
	g.Printf("[global::System.Runtime.InteropServices.LibraryImport(LibraryName)]\n")
	g.Printf("internal static partial %s %s(%s);\n\n", g.csFlatReturnType(res), sym, strings.Join(args, ", "))
}

func (g *CSharpGen) genLibraryImportGetter(sym string, t types.Type, hasSelf bool) {
	var args []string
	if hasSelf {
		args = append(args, "int refnum")
	}
	ret := "void"
	if isBufferType(t) {
		args = append(args, "void** out_ptr", "int* out_len")
	} else {
		ret = g.csFlatType(t)
	}
	g.Printf("[global::System.Runtime.InteropServices.LibraryImport(LibraryName)]\n")
	g.Printf("internal static partial %s %s(%s);\n\n", ret, sym, strings.Join(args, ", "))
}

func (g *CSharpGen) genLibraryImportSetter(sym string, t types.Type, hasSelf bool) {
	var args []string
	if hasSelf {
		args = append(args, "int refnum")
	}
	if isBufferType(t) {
		args = append(args, "void* v_ptr", "int v_len")
	} else {
		args = append(args, fmt.Sprintf("%s v", g.csFlatType(t)))
	}
	g.Printf("[global::System.Runtime.InteropServices.LibraryImport(LibraryName)]\n")
	g.Printf("internal static partial void %s(%s);\n\n", sym, strings.Join(args, ", "))
}

func (g *CSharpGen) genCallbacksClass() {
	var ifaces []interfaceInfo
	for _, iface := range g.interfaces {
		if len(g.flatCallbackMethods(iface)) > 0 {
			ifaces = append(ifaces, iface)
		}
	}
	if len(ifaces) == 0 {
		return
	}

	g.Printf("internal static unsafe class %s\n{\n", csCallbacksClassName(g.Pkg))
	g.Indent()
	g.Printf("internal static void Register()\n{\n")
	g.Indent()
	for _, iface := range ifaces {
		iName := iface.obj.Name()
		vtVar := fmt.Sprintf("vt_%s", iName)
		g.Printf("var %s = new __Gobind_VTable_%s_%s\n{\n", vtVar, g.pkgPrefix, iName)
		g.Indent()
		for _, m := range g.flatCallbackMethods(iface) {
			g.Printf("fn_%s = &__cb_%s_%s,\n", m.Name(), iName, m.Name())
		}
		g.Outdent()
		g.Printf("};\n")
		g.Printf("%s.gobind_register_%s_%s(&%s);\n", g.nativeClassName(), g.pkgPrefix, iName, vtVar)
	}
	g.Outdent()
	g.Printf("}\n")

	for _, iface := range ifaces {
		for _, m := range g.flatCallbackMethods(iface) {
			g.Printf("\n")
			g.genManagedCallbackMethod(iface, m)
		}
	}

	g.Outdent()
	g.Printf("}\n")
}

func (g *CSharpGen) genManagedCallbackMethod(iface interfaceInfo, m *types.Func) {
	iName := iface.obj.Name()
	seq := g.seqType("GoSeq")
	sig := m.Type().(*types.Signature)
	params := sig.Params()
	res := sig.Results()

	var cbArgs []string
	cbArgs = append(cbArgs, "int refnum")
	cbArgs = append(cbArgs, g.csFlatNamedParams(params)...)
	cbArgs = append(cbArgs, g.csFlatNamedOutParams(res)...)

	g.Printf("[global::System.Runtime.InteropServices.UnmanagedCallersOnly(CallConvs = [typeof(global::System.Runtime.CompilerServices.CallConvCdecl)])]\n")
	g.Printf("private static %s __cb_%s_%s(%s)\n{\n", g.csFlatReturnType(res), iName, m.Name(), strings.Join(cbArgs, ", "))
	g.Indent()
	g.Printf("try\n{\n")
	g.Indent()
	g.Printf("var __target = (%s)%s.GetForeignObject(refnum);\n", g.csInterfaceName(g.Pkg, iName), seq)
	var callArgs []string
	for i := 0; i < params.Len(); i++ {
		t := params.At(i).Type()
		argVar := fmt.Sprintf("__arg%d", i)
		switch {
		case isStringType(t):
			g.Printf("string %s = %s.ReadStringBorrowed(p%d_ptr, p%d_len);\n", argVar, seq, i, i)
		case isBytesSlice(t):
			g.Printf("byte[] %s = %s.ReadBytesBorrowed(p%d_ptr, p%d_len);\n", argVar, seq, i, i)
		default:
			g.Printf("%s %s = %s;\n", g.csType(t), argVar, g.unmarshalScalar(fmt.Sprintf("p%d", i), t))
		}
		callArgs = append(callArgs, argVar)
	}
	callExpr := fmt.Sprintf("__target.%s(%s)", m.Name(), strings.Join(callArgs, ", "))

	var t0 types.Type
	if res.Len() > 0 {
		t0 = res.At(0).Type()
	}
	returnsError := res.Len() > 0 && isErrorType(res.At(res.Len()-1).Type())
	switch {
	case res.Len() == 0:
		g.Printf("%s;\n", callExpr)
	case res.Len() == 1 && returnsError:
		g.Printf("%s;\n", callExpr)
		g.Printf("return %s.NullRefNum;\n", seq)
	default:
		g.Printf("%s __res = %s;\n", g.csType(t0), callExpr)
		if res.Len() == 2 {
			g.Printf("*out_err = %s.NullRefNum;\n", seq)
		}
		switch {
		case isStringType(t0):
			g.Printf("%s.AllocString(__res, out *out_ptr, out *out_len);\n", seq)
		case isBytesSlice(t0):
			g.Printf("%s.AllocBytes(__res, out *out_ptr, out *out_len);\n", seq)
		default:
			g.Printf("return %s;\n", g.marshalScalar("__res", t0))
		}
	}
	g.Outdent()
	g.Printf("}\n")

	g.Printf("catch (global::System.Exception __ex)\n{\n")
	g.Indent()
	switch {
	case res.Len() == 1 && returnsError:
		g.Printf("return %s.ErrorToRefNum(__ex);\n", seq)
	case returnsError:
		g.Printf("*out_err = %s.ErrorToRefNum(__ex);\n", seq)
	default:
		g.Printf("%s.Unhandled(__ex);\n", seq)
	}
	switch {
	case t0 == nil || res.Len() == 1 && returnsError:
	case isBufferType(t0):
		g.Printf("*out_ptr = null;\n")
		g.Printf("*out_len = 0;\n")
	case isRefOrPointerType(t0):
		g.Printf("return %s.NullRefNum;\n", seq)
	default:
		g.Printf("return default;\n")
	}
	g.Outdent()
	g.Printf("}\n")

	g.Outdent()
	g.Printf("}\n")
}

var csharpKeywords = map[string]bool{
	"abstract": true, "as": true, "base": true, "bool": true, "break": true,
	"byte": true, "case": true, "catch": true, "char": true, "checked": true,
	"class": true, "const": true, "continue": true, "decimal": true, "default": true,
	"delegate": true, "do": true, "double": true, "else": true, "enum": true,
	"event": true, "explicit": true, "extern": true, "false": true, "finally": true,
	"fixed": true, "float": true, "for": true, "foreach": true, "goto": true,
	"if": true, "implicit": true, "in": true, "int": true, "interface": true,
	"internal": true, "is": true, "lock": true, "long": true, "namespace": true,
	"new": true, "null": true, "object": true, "operator": true, "out": true,
	"override": true, "params": true, "private": true, "protected": true, "public": true,
	"readonly": true, "ref": true, "return": true, "sbyte": true, "sealed": true,
	"short": true, "sizeof": true, "stackalloc": true, "static": true, "string": true,
	"struct": true, "switch": true, "this": true, "throw": true, "true": true,
	"try": true, "typeof": true, "uint": true, "ulong": true, "unchecked": true,
	"unsafe": true, "ushort": true, "using": true, "virtual": true, "void": true,
	"volatile": true, "while": true,
}
