package compiler

// Even a straight-line chain of additions can double a string on
// every instruction. Check the combined length before allocating,
// including in case setup, after a helper call or inside a check.
const ConcatLimit = "model: string concatenation exceeds model allocation limit"

func TextOverflow(a, b string) string {
	return Fragment("int64(len(%s))+int64(len(%s))>@st.MaxText", a, b)
}
