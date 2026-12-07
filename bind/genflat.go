// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package bind

import (
	"fmt"
	"go/types"
	"strings"
)

type FlatGen struct {
	*Generator
}

func DefaultFlatLibName(pkgName string) string {
	if strings.HasPrefix(pkgName, "lib") {
		return pkgName
	}
	return "lib" + pkgName
}

func (g *Generator) isFlatSupported(t types.Type) bool {
	return !isWrapperType(t) && g.isSupported(t)
}

func (g *Generator) isFlatSigTypesSupported(t types.Type) bool {
	sig := t.(*types.Signature)
	params := sig.Params()
	for i := 0; i < params.Len(); i++ {
		if !g.isFlatSupported(params.At(i).Type()) {
			return false
		}
	}
	res := sig.Results()
	for i := 0; i < res.Len(); i++ {
		if !g.isFlatSupported(res.At(i).Type()) {
			return false
		}
	}
	return true
}

func (g *Generator) isFlatSigSupported(t types.Type) bool {
	if !g.isFlatSigTypesSupported(t) {
		return false
	}
	res := t.(*types.Signature).Results()
	return res.Len() <= 2 && (res.Len() != 2 || isErrorType(res.At(1).Type()))
}

func (g *Generator) checkFlatSigResult(f *types.Func) bool {
	if !g.isFlatSigTypesSupported(f.Type()) {
		return false
	}
	res := f.Type().(*types.Signature).Results()
	if res.Len() > 2 || (res.Len() == 2 && !isErrorType(res.At(1).Type())) {
		g.errorf("functions and methods must return either zero or one values, and optionally an error: %s", f)
		return false
	}
	return true
}

func (g *Generator) constructorsByType() map[*types.TypeName][]*types.Func {
	constructors := make(map[*types.TypeName][]*types.Func)
	for _, f := range g.funcs {
		if t := g.constructorType(f); t != nil {
			if f.Name() == "New"+t.Name() {
				constructors[t] = append([]*types.Func{f}, constructors[t]...)
			} else {
				constructors[t] = append(constructors[t], f)
			}
		}
	}
	return constructors
}

func (g *Generator) flatCallbackMethods(iface interfaceInfo) []*types.Func {
	if !iface.summary.implementable {
		return nil
	}
	var methods []*types.Func
	for _, m := range iface.summary.callable {
		if g.isFlatSigSupported(m.Type()) {
			methods = append(methods, m)
		}
	}
	return methods
}

func isBytesSlice(t types.Type) bool {
	s, ok := t.(*types.Slice)
	if !ok {
		return false
	}
	e, ok := s.Elem().(*types.Basic)
	return ok && e.Kind() == types.Uint8
}

func isBufferType(t types.Type) bool {
	return isStringType(t) || isBytesSlice(t)
}

func isStringType(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && (b.Kind() == types.String || b.Kind() == types.UntypedString)
}

func isBoolType(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && (b.Kind() == types.Bool || b.Kind() == types.UntypedBool)
}

func (g *FlatGen) cFlatType(t types.Type) string {
	if isErrorType(t) {
		return "int32_t"
	}
	switch t := t.(type) {
	case *types.Basic:
		switch t.Kind() {
		case types.Bool, types.UntypedBool:
			return "uint8_t"
		case types.Int8:
			return "int8_t"
		case types.Uint8:
			return "uint8_t"
		case types.Int16:
			return "int16_t"
		case types.Int32, types.UntypedRune:
			return "int32_t"
		case types.Int, types.Int64, types.UntypedInt:
			return "int64_t"
		case types.Float32:
			return "float"
		case types.Float64, types.UntypedFloat:
			return "double"
		default:
			g.errorf("unsupported basic type: %s", t)
		}
	case *types.Pointer, *types.Named:
		return "int32_t"
	default:
		g.errorf("unsupported flat C type: %s", t)
	}
	return "int32_t"
}

func cIndexedParamName(_ *types.Tuple, pos int) string {
	return fmt.Sprintf("p%d", pos)
}

func (g *FlatGen) GenH() error {
	pname := g.pkgName
	if pname == "" {
		pname = "universe"
	}
	g.Printf(gobindPreamble)
	g.Printf("#ifndef __GO_%s_FLAT_H__\n", strings.ToUpper(pname))
	g.Printf("#define __GO_%s_FLAT_H__\n\n", strings.ToUpper(pname))
	g.Printf("#include \"seq_flat.h\"\n\n")

	for _, iface := range g.interfaces {
		methods := g.flatCallbackMethods(iface)
		if len(methods) == 0 {
			continue
		}
		for _, m := range methods {
			g.genInterfaceMethodSignature(m, iface.obj.Name(), true, cIndexedParamName)
		}
		vtName := fmt.Sprintf("gobind_vtable_%s_%s", g.pkgPrefix, iface.obj.Name())
		g.Printf("\ntypedef struct %s {\n", vtName)
		g.Indent()
		for _, m := range methods {
			g.genCFuncPtrField(m)
		}
		g.Outdent()
		g.Printf("} %s;\n", vtName)
		g.Printf("GOBIND_EXPORT void gobind_register_%s_%s(const %s *vtable);\n\n", g.pkgPrefix, iface.obj.Name(), vtName)
	}

	g.Printf("#endif\n")
	if len(g.err) > 0 {
		return g.err
	}
	return nil
}

func (g *FlatGen) genCFuncPtrField(m *types.Func) {
	sig := m.Type().(*types.Signature)
	params := sig.Params()
	res := sig.Results()

	retType := g.cFlatReturnType(res)
	var cParams []string
	cParams = append(cParams, "int32_t refnum")
	cParams = append(cParams, g.cFlatParams(params)...)
	cParams = append(cParams, g.cFlatOutParams(res)...)
	g.Printf("%s (*fn_%s)(%s);\n", retType, m.Name(), strings.Join(cParams, ", "))
}

func (g *FlatGen) cFlatReturnType(res *types.Tuple) string {
	switch res.Len() {
	case 0:
		return "void"
	case 1:
		t0 := res.At(0).Type()
		if isBufferType(t0) {
			return "void"
		}
		return g.cFlatType(t0)
	case 2:
		t0 := res.At(0).Type()
		if isBufferType(t0) {
			return "void"
		}
		return g.cFlatType(t0)
	}
	return "void"
}

func (g *FlatGen) cFlatParams(params *types.Tuple) []string {
	var out []string
	for i := 0; i < params.Len(); i++ {
		t := params.At(i).Type()
		if isBufferType(t) {
			out = append(out, fmt.Sprintf("void *p%d_ptr", i), fmt.Sprintf("int32_t p%d_len", i))
		} else {
			out = append(out, fmt.Sprintf("%s p%d", g.cFlatType(t), i))
		}
	}
	return out
}

func (g *FlatGen) cFlatOutParams(res *types.Tuple) []string {
	var out []string
	switch res.Len() {
	case 1:
		t0 := res.At(0).Type()
		if isBufferType(t0) {
			out = append(out, "void **out_ptr", "int32_t *out_len")
		}
	case 2:
		t0 := res.At(0).Type()
		if isBufferType(t0) {
			out = append(out, "void **out_ptr", "int32_t *out_len")
		}
		out = append(out, "int32_t *out_err")
	}
	return out
}

func (g *FlatGen) GenC() error {
	pname := g.pkgName
	if pname == "" {
		pname = "universe"
	}
	g.Printf(gobindPreamble)
	g.Printf("#include \"seq.h\"\n")
	g.Printf("#include \"_cgo_export.h\"\n")
	g.Printf("#include %q\n\n", pname+"_flat.h")

	for _, f := range g.funcs {
		if !g.checkFlatSigResult(f) {
			continue
		}
		g.genCExportFunc(fmt.Sprintf("proxy%s__%s", g.pkgPrefix, f.Name()), f.Type().(*types.Signature), false)
	}

	for _, s := range g.structs {
		sName := s.obj.Name()
		g.Printf("GOBIND_EXPORT int32_t gobind_new_%s_%s(void) {\n", g.pkgPrefix, sName)
		g.Indent()
		g.Printf("return new_%s_%s();\n", g.pkgName, sName)
		g.Outdent()
		g.Printf("}\n\n")

		for _, f := range exportedFields(s.t) {
			if !g.isFlatSupported(f.Type()) {
				continue
			}
			g.genCExportGetter(fmt.Sprintf("proxy%s_%s_%s_Get", g.pkgPrefix, sName, f.Name()), f.Type(), true)
			g.genCExportSetter(fmt.Sprintf("proxy%s_%s_%s_Set", g.pkgPrefix, sName, f.Name()), f.Type(), true)
		}

		for _, m := range exportedMethodSet(types.NewPointer(s.obj.Type())) {
			if !g.checkFlatSigResult(m) {
				continue
			}
			g.genCExportFunc(fmt.Sprintf("proxy%s_%s_%s", g.pkgPrefix, sName, m.Name()), m.Type().(*types.Signature), true)
		}
	}

	for _, v := range g.vars {
		if !g.isFlatSupported(v.Type()) {
			continue
		}
		g.genCExportGetter(fmt.Sprintf("var_get%s_%s", g.pkgPrefix, v.Name()), v.Type(), false)
		g.genCExportSetter(fmt.Sprintf("var_set%s_%s", g.pkgPrefix, v.Name()), v.Type(), false)
	}

	for _, iface := range g.interfaces {
		iName := iface.obj.Name()
		for _, m := range iface.summary.callable {
			if !g.checkFlatSigResult(m) {
				continue
			}
			g.genCExportFunc(fmt.Sprintf("proxy%s_%s_%s", g.pkgPrefix, iName, m.Name()), m.Type().(*types.Signature), true)
		}
		methods := g.flatCallbackMethods(iface)
		if len(methods) == 0 {
			continue
		}
		vtName := fmt.Sprintf("gobind_vtable_%s_%s", g.pkgPrefix, iName)
		vtVar := fmt.Sprintf("_vtable_%s_%s", g.pkgPrefix, iName)
		g.Printf("static %s %s;\n\n", vtName, vtVar)
		g.Printf("GOBIND_EXPORT void gobind_register_%s_%s(const %s *vtable) {\n", g.pkgPrefix, iName, vtName)
		g.Indent()
		g.Printf("%s = *vtable;\n", vtVar)
		g.Outdent()
		g.Printf("}\n\n")

		for _, m := range methods {
			g.genCInterfaceCallback(iName, vtVar, m)
		}
	}

	if len(g.err) > 0 {
		return g.err
	}
	return nil
}

func (g *FlatGen) genCExportFunc(cgoSym string, sig *types.Signature, hasSelf bool) {
	params := sig.Params()
	res := sig.Results()
	retType := g.cFlatReturnType(res)

	var cParams []string
	if hasSelf {
		cParams = append(cParams, "int32_t refnum")
	}
	cParams = append(cParams, g.cFlatParams(params)...)
	cParams = append(cParams, g.cFlatOutParams(res)...)
	paramStr := "void"
	if len(cParams) > 0 {
		paramStr = strings.Join(cParams, ", ")
	}

	g.Printf("GOBIND_EXPORT %s gobind_%s(%s) {\n", retType, cgoSym, paramStr)
	g.Indent()

	var callArgs []string
	if hasSelf {
		callArgs = append(callArgs, "refnum")
	}
	for i := 0; i < params.Len(); i++ {
		t := params.At(i).Type()
		switch {
		case isStringType(t):
			g.Printf("nstring _p%d = {p%d_ptr, p%d_len};\n", i, i, i)
			callArgs = append(callArgs, fmt.Sprintf("_p%d", i))
		case isBytesSlice(t):
			g.Printf("nbyteslice _p%d = {p%d_ptr, p%d_len};\n", i, i, i)
			callArgs = append(callArgs, fmt.Sprintf("_p%d", i))
		case isBoolType(t):
			callArgs = append(callArgs, fmt.Sprintf("(char)(p%d ? 1 : 0)", i))
		default:
			callArgs = append(callArgs, fmt.Sprintf("(%s)p%d", g.cgoType(t), i))
		}
	}

	callExpr := fmt.Sprintf("%s(%s)", cgoSym, strings.Join(callArgs, ", "))
	switch res.Len() {
	case 0:
		g.Printf("%s;\n", callExpr)
	case 1:
		t0 := res.At(0).Type()
		g.Printf("%s _res = %s;\n", g.cgoType(t0), callExpr)
		if isBufferType(t0) {
			g.Printf("*out_ptr = _res.ptr;\n")
			g.Printf("*out_len = _res.len;\n")
		} else if isBoolType(t0) {
			g.Printf("return _res != 0 ? 1 : 0;\n")
		} else {
			g.Printf("return (%s)_res;\n", retType)
		}
	case 2:
		t0 := res.At(0).Type()
		g.Printf("struct %s_return _res = %s;\n", cgoSym, callExpr)
		g.Printf("*out_err = _res.r1;\n")
		if isBufferType(t0) {
			g.Printf("*out_ptr = _res.r0.ptr;\n")
			g.Printf("*out_len = _res.r0.len;\n")
		} else if isBoolType(t0) {
			g.Printf("return _res.r0 != 0 ? 1 : 0;\n")
		} else {
			g.Printf("return (%s)_res.r0;\n", retType)
		}
	}

	g.Outdent()
	g.Printf("}\n\n")
}

func (g *FlatGen) genCExportGetter(cgoSym string, t types.Type, hasSelf bool) {
	var cParams []string
	var callArgs string
	if hasSelf {
		cParams = append(cParams, "int32_t refnum")
		callArgs = "refnum"
	}
	retType := "void"
	if isBufferType(t) {
		cParams = append(cParams, "void **out_ptr", "int32_t *out_len")
	} else {
		retType = g.cFlatType(t)
	}
	paramStr := "void"
	if len(cParams) > 0 {
		paramStr = strings.Join(cParams, ", ")
	}

	g.Printf("GOBIND_EXPORT %s gobind_%s(%s) {\n", retType, cgoSym, paramStr)
	g.Indent()
	g.Printf("%s _res = %s(%s);\n", g.cgoType(t), cgoSym, callArgs)
	if isBufferType(t) {
		g.Printf("*out_ptr = _res.ptr;\n")
		g.Printf("*out_len = _res.len;\n")
	} else if isBoolType(t) {
		g.Printf("return _res != 0 ? 1 : 0;\n")
	} else {
		g.Printf("return (%s)_res;\n", retType)
	}
	g.Outdent()
	g.Printf("}\n\n")
}

func (g *FlatGen) genCExportSetter(cgoSym string, t types.Type, hasSelf bool) {
	var cParams []string
	var callArgs []string
	if hasSelf {
		cParams = append(cParams, "int32_t refnum")
		callArgs = append(callArgs, "refnum")
	}
	if isBufferType(t) {
		cParams = append(cParams, "void *v_ptr", "int32_t v_len")
	} else {
		cParams = append(cParams, fmt.Sprintf("%s v", g.cFlatType(t)))
	}

	g.Printf("GOBIND_EXPORT void gobind_%s(%s) {\n", cgoSym, strings.Join(cParams, ", "))
	g.Indent()
	switch {
	case isStringType(t):
		g.Printf("nstring _v = {v_ptr, v_len};\n")
		callArgs = append(callArgs, "_v")
	case isBytesSlice(t):
		g.Printf("nbyteslice _v = {v_ptr, v_len};\n")
		callArgs = append(callArgs, "_v")
	case isBoolType(t):
		callArgs = append(callArgs, "(char)(v ? 1 : 0)")
	default:
		callArgs = append(callArgs, fmt.Sprintf("(%s)v", g.cgoType(t)))
	}
	g.Printf("%s(%s);\n", cgoSym, strings.Join(callArgs, ", "))
	g.Outdent()
	g.Printf("}\n\n")
}

func (g *FlatGen) genCInterfaceCallback(iName, vtVar string, m *types.Func) {
	sig := m.Type().(*types.Signature)
	params := sig.Params()
	res := sig.Results()

	g.genInterfaceMethodSignature(m, iName, false, cIndexedParamName)
	g.Indent()

	var cbArgs []string
	cbArgs = append(cbArgs, "refnum")
	for i := 0; i < params.Len(); i++ {
		t := params.At(i).Type()
		switch {
		case isBufferType(t):
			cbArgs = append(cbArgs, fmt.Sprintf("p%d.ptr", i), fmt.Sprintf("p%d.len", i))
		case isBoolType(t):
			cbArgs = append(cbArgs, fmt.Sprintf("(uint8_t)(p%d != 0 ? 1 : 0)", i))
		default:
			cbArgs = append(cbArgs, fmt.Sprintf("(%s)p%d", g.cFlatType(t), i))
		}
	}

	switch res.Len() {
	case 0:
		g.Printf("%s.fn_%s(%s);\n", vtVar, m.Name(), strings.Join(cbArgs, ", "))
	case 1:
		t0 := res.At(0).Type()
		if isBufferType(t0) {
			g.Printf("void *_r0_ptr = NULL;\n")
			g.Printf("int32_t _r0_len = 0;\n")
			cbArgs = append(cbArgs, "&_r0_ptr", "&_r0_len")
			g.Printf("%s.fn_%s(%s);\n", vtVar, m.Name(), strings.Join(cbArgs, ", "))
		} else {
			g.Printf("%s _r0 = %s.fn_%s(%s);\n", g.cFlatType(t0), vtVar, m.Name(), strings.Join(cbArgs, ", "))
		}
	case 2:
		t0 := res.At(0).Type()
		g.Printf("int32_t _err = 41;\n")
		if isBufferType(t0) {
			g.Printf("void *_r0_ptr = NULL;\n")
			g.Printf("int32_t _r0_len = 0;\n")
			cbArgs = append(cbArgs, "&_r0_ptr", "&_r0_len", "&_err")
			g.Printf("%s.fn_%s(%s);\n", vtVar, m.Name(), strings.Join(cbArgs, ", "))
		} else {
			cbArgs = append(cbArgs, "&_err")
			g.Printf("%s _r0 = %s.fn_%s(%s);\n", g.cFlatType(t0), vtVar, m.Name(), strings.Join(cbArgs, ", "))
		}
	}

	for i := 0; i < params.Len(); i++ {
		if isStringType(params.At(i).Type()) {
			g.Printf("if (p%d.ptr != NULL) {\n", i)
			g.Indent()
			g.Printf("gobind_free(p%d.ptr);\n", i)
			g.Outdent()
			g.Printf("}\n")
		}
	}

	switch res.Len() {
	case 1:
		t0 := res.At(0).Type()
		switch {
		case isStringType(t0):
			g.Printf("nstring _sres = {_r0_ptr, _r0_len};\n")
			g.Printf("return _sres;\n")
		case isBytesSlice(t0):
			g.Printf("nbyteslice _sres = {_r0_ptr, _r0_len};\n")
			g.Printf("return _sres;\n")
		case isBoolType(t0):
			g.Printf("return (char)(_r0 ? 1 : 0);\n")
		default:
			g.Printf("return (%s)_r0;\n", g.cgoType(t0))
		}
	case 2:
		t0 := res.At(0).Type()
		retStruct := fmt.Sprintf("struct cproxy%s_%s_%s_return", g.pkgPrefix, iName, m.Name())
		switch {
		case isStringType(t0):
			g.Printf("nstring _s0 = {_r0_ptr, _r0_len};\n")
			g.Printf("%s _sres = {_s0, _err};\n", retStruct)
		case isBytesSlice(t0):
			g.Printf("nbyteslice _s0 = {_r0_ptr, _r0_len};\n")
			g.Printf("%s _sres = {_s0, _err};\n", retStruct)
		case isBoolType(t0):
			g.Printf("%s _sres = {(char)(_r0 ? 1 : 0), _err};\n", retStruct)
		default:
			g.Printf("%s _sres = {(%s)_r0, _err};\n", retStruct, g.cgoType(t0))
		}
		g.Printf("return _sres;\n")
	}

	g.Outdent()
	g.Printf("}\n\n")
}

func isRefOrPointerType(t types.Type) bool {
	if isErrorType(t) {
		return true
	}
	switch t.(type) {
	case *types.Pointer, *types.Named:
		return true
	}
	return false
}
