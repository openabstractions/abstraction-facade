# Empty native owned host

`ServeEmpty` is Windows amd64/arm64 transport glue to the application-local
Facade AppModel ABI2 DLL. It creates one native core and MCP session, pumps
complete bounded stdio frames and native events, and retires both on EOF or
cancellation. C++ owns all MCP parsing, tools, refusal and lifecycle semantics.
The caller transfers both closable streams and supplies an absolute DLL path
and its native directory's service-issued instance. Closing the supplied
streams must interrupt blocked I/O; native Windows pipes satisfy this contract.

`ServeOwned` wraps this transport with the selected native applications@3
owner's announcement, bounded lease renewal and withdrawal. A refused or lost
first reply fails startup without substituting a local instance or replaying
the announcement. Lease failure retires the host. It performs no registration.

This minimum binding registers no application callbacks, kinds, commands or
contexts. Its served description is empty. It grants no OA authority and performs
no registration. Other platforms refuse host mode; ordinary application builds
remain supported. `panel_review.ps1 -Examples` builds the actual Windows x64
example images and their ABI2 DLL, embedding their applications@3 manifests.
Signed source and actual person-kept registration remain separate prerequisites.
Actual development receiving covers Windows x64; Windows arm64 execution remains
unproven. Generated application profiles are explicitly empty because these
examples consume no selection policy or model.
