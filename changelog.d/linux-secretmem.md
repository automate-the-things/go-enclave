### Fixed

- **linux-secretmem**: A secretmem `Import` or `OpenIn` whose rollback munmap is refused now keeps its `Allocator` charge until `WipeAll` releases the pages, instead of refunding it while the kernel still counts the pages as locked.
