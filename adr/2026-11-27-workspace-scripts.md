# Build workspace scripts inside the worker

Keep scripts in workspace storage. Compile them inside the worker using its declared toolchain. Worker replacement preserves source files and follows the declared lifetime of compiled artifacts.

Invariant `adr.workspace-scripts.worker-replacement`.
