//go:build schedtest_compiledonly && !schedtest_ssa

package modeltest

import (
	"os"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/fresh"
)

type testVariants []schedtest.TestVariant

func (v *testVariants) add(owner any, cfg schedtest.ModelConfig) {
	*v = append(*v, schedtest.TestVariant{Owner: owner, Config: cfg})
}

func (v *testVariants) replace(owner any, from, to string) {
	v.add(owner, schedtest.ModelConfig{Replace: map[string]string{from: to}})
}

func (v *testVariants) nativeReplay() error {
	src, err := os.ReadFile("native_case_test.go")
	if err != nil {
		return err
	}
	v.add(TestNativeCaseConfig, schedtest.ModelConfig{Overlay: map[string][]byte{"native_case_test.go": src}})
	v.add(TestNativeModelStop, schedtest.ModelConfig{Reject: []string{"modeltest.nativeRejectedStop"}})
	replace := v.replace
	replace(TestNativeBoundsPanic, "modeltest.nativeBound", "otherBound")
	replace(TestNativeFaultIdentity, "modeltest.firstNativeFault", "otherNativeFault")
	replace(countedLostUpdate, "modeltest.countSetup", "skipCount")
	replace(TestNativeCasePanic, "modeltest.nativeBoom", "differentBoom")
	replace(TestNativeNamedPanic, "modeltest.plainBoom", "namedBoom")
	replace(TestNativeNamedPanic, "modeltest.stringBoom", "reasonBoom")
	replace(TestNativeErrorPanic, "modeltest.codeOne", "codeTwo")
	replace(TestNativeAggregatePanic, "modeltest.pairOne", "pairTwo")
	replace(TestNativeLocalPanic, "modeltest.localPanic", "otherLocalPanic")
	replace(TestNativeRuntimePanic, "modeltest.pretendDivision", "nativeDivision")
	replace(TestNativeSentinelPanic, "modeltest.panicEOF", "panicFresh")
	replace(TestNativeSentinelPanic, "modeltest.panicFresh", "panicEOF")
	replace(TestNativePrivateSentinel, "modeltest.panicPrivate", "privateFresh")
	replace(TestNativePrivateSentinel, "modeltest.privateFresh", "panicPrivate")
	replace(TestNativePrivateSentinel, "modeltest.otherFresh", "privateFresh")
	replace(TestNativeGenericIdentifier, "modeltest.originalIdentifier", "otherIdentifier")
	replace(TestNativeGenericIdentifier, "modeltest.otherIdentifier", "originalIdentifier")
	replace(TestNativeJoinedIdentity, "modeltest.sharedCause", "separateCauses")
	replace(TestNativeJoinedIdentity, "modeltest.separateCauses", "sharedCause")
	replace(TestNativeCancellationPanic, "modeltest.nativeCancelled", "nativeDeferred")
	replace(TestNativeCheckPanic, "modeltest.panicInActor", "panicInCheck")
	replace(TestNativeCheckPanic, "modeltest.panicInCheck", "panicInActor")
	replace(TestNativeShadowedPanic, "modeltest.panicLocalCode", "panicPackageCode")
	replace(TestNativeShadowedPanic, "modeltest.panicPackageCode", "panicLocalCode")
	replace(TestNativeSpecPanicValue, "modeltest.nativeSpecInput", "replacedSpecInput")
	replace(TestNativeLinearCompletion, "modeltest.extraSpecStep", "skipSpecStep")
	replace(TestNativeSpecPanicGraph, "modeltest.nativeSpecInput", "replacedSpecInput")
	for _, tc := range panicIdentityChanges() {
		replace(TestNativePanicIdentity, "modeltest."+tc.actual, tc.replacement)
	}
	for _, tc := range []struct {
		owner   any
		changes [][2]string
	}{
		{TestNativeBuiltinErrorPanic, builtinErrorChanges()},
		{TestNativeWrappedPanic, wrappedPanicChanges()},
	} {
		for _, change := range tc.changes {
			if change[0] != "" {
				replace(tc.owner, "modeltest."+change[0], change[1])
			}
		}
	}
	replace(TestReplayNativePanicOrigin, "modeltest.operationPanic", "operationOK")
	replace(TestReplayNativePanicOrigin, "modeltest.operationOK", "operationStringPanic")
	replace(TestNativeReplacementMismatch, "strconv.FormatInt", schedtest.Replacement(fixedCode))
	for _, owner := range []any{countedLostUpdate, TestReplayNativeRefusesInterpretedConditions} {
		replace(owner, "modeltest.countSetup", schedtest.Replacement(skipCount))
	}
	return nil
}

func (v *testVariants) configurations() {
	v.add(fresh.Setup, schedtest.ModelConfig{FreshGlobals: true})
	v.add(TestGenericPoolFactory, schedtest.ModelConfig{Pools: map[string]string{"modeltest.genericPool": "genericFactory"}})
	v.add(TestSentinelTypes, sentinelConfig)
	v.add(TestSentinelNames, sentinelConfig)
	v.add(TestErrnoIs, schedtest.ModelConfig{Sentinels: []string{"os.ErrPermission", "os.ErrNotExist", "errors.ErrUnsupported"}})
	for _, owner := range []any{TestSentinelFailureText, TestSentinelPanicText} {
		v.add(owner, schedtest.ModelConfig{Sentinels: []string{"modeltest.errOpaque"}})
	}
	for _, name := range []string{"errInit", "errHelper", "errTest", "errMethod", "errPtr"} {
		v.add(TestGlobalSentinel, schedtest.ModelConfig{Sentinels: []string{"modeltest." + name}})
	}
	replace := v.replace
	replace(TestReplacement, "strconv.FormatInt", "fixedCode")
	replace(TestReplacement, "strconv.FormatInt", "externalCode")
	replace(TestReplacementReceiver, "modeltest.reason.err", schedtest.Replacement(reasonError))
	replace(TestGlobalReplaced, "modeltest.limit.bump", schedtest.Replacement(keepLimit))
	replace(TestGlobalReplaced, "modeltest.limit.get", schedtest.Replacement(fixedLimit))
	replace(TestAliasReceiver, "modeltest.aliased.get", schedtest.Replacement(fixedGet))
	replace(TestImportedMethod, "github.com/loov/schedtest/internal/modeltest/testdata/boundary.Value.Read", schedtest.Replacement(constantRead))
	replace(TestReplacedOperation, "sync.WaitGroup.Done", "finishTwice")
	replace(TestReplacedOperation, "time.Sleep", "noSleep")
	for _, owner := range []any{TestReplaceErrno, TestFormatReplacedErrno, TestFormatJoinedErrno} {
		replace(owner, "syscall.Errno.Error", schedtest.Replacement(errnoReplacement))
	}
	v.add(TestReplaceErrnoIs, schedtest.ModelConfig{
		Replace:   map[string]string{"syscall.Errno.Is": schedtest.Replacement(errnoIsReplacement)},
		Sentinels: []string{"os.ErrPermission", "os.ErrNotExist"},
	})
	const key = "modeltest.environmentReader.Read"
	read := schedtest.Replacement(readReplacement)
	replace(TestReplaceInvoke, key, read)
	replace(TestReplaceInvoke, key, "readMissing")
	v.add(TestReplaceInvokeOnce, schedtest.ModelConfig{Replace: map[string]string{
		key: read, "modeltest.readReplacement": schedtest.Replacement(secondReadReplacement),
	}})
	for _, cfg := range []schedtest.ModelConfig{{Reject: []string{key}}, {Yield: []string{key}}} {
		cfg.Replace = map[string]string{key: read}
		v.add(TestConflictingMethodDirectives, cfg)
	}
	replace(TestReplaceGlobalFunction, "modeltest.originalHook", schedtest.Replacement(replacedHook))
	replace(TestReplaceGlobalFunction, "modeltest.originalHook", read)
}
