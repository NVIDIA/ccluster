### Security
- The operator and compute-ssh images and the `ccluster` CLI release tarballs are built
  with Go 1.27.5, picking up its fixes for excessive CPU and memory use on crafted input
  in `net/http`, `mime/multipart` and `encoding/json`, and an HTTP/2 connection-pooling
  fix for HTTPS proxies in `net/http`.
