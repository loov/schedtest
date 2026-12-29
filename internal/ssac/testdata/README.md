# Compiler inputs

These packages need a driver to select build flags, edit source files,
check intentional failures or compare saved plans. Go skips this
directory when expanding `./...`.

Add ordinary scenarios and graph comparisons to
[internal/compilertest](../../compilertest/).
