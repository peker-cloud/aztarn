<!-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Detail block dictionaries

`NNNN.zdict` is dictionary number NNNN of the call detail blocks. Stored blocks name the number they need, so a file here is **never changed or removed**; a better dictionary gets the next number. `go run ./tools/dicttrain -out internal/calldetail/dict/NNNN.zdict` builds one, from synthetic traffic only.
