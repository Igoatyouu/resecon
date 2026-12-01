# SoftEther VPN client protocol

This document describes the wire protocol a SoftEther VPN client speaks to a
SoftEther VPN Server, as needed by a compatible implementation such as resecon.

**Scope**

- Authentication: password (`authtype=1`), plain password (`authtype=2`, for
  RADIUS / NT domain users) and anonymous (`authtype=0`).
- A single TCP connection. No UDP acceleration, no compression.
- Direct connection or through an HTTP `CONNECT` proxy.

**Sources**

Everything here was taken from SoftEtherVPN upstream `master`, commit `40120e1`
(2026-10-01). Source references are written as `file:function`, with paths
relative to `src/` (for example `Cedar/Protocol.c:ClientConnect`). Everything was
checked directly against that source, except statements marked **(inferred)**.

Paragraphs starting with **resecon:** describe where resecon's implementation
(`internal/proto`, `internal/transport`) deliberately differs from the upstream
client or makes a specific choice.

All integers on the wire are **big-endian** unless stated otherwise.

## Contents

0. [Overview](#0-overview)
1. [Connection sequence](#1-connection-sequence)
   1. [TCP, proxy and TLS](#11-tcp-proxy-and-tls)
   2. [Signature upload](#12-signature-upload)
   3. [Hello](#13-hello)
   4. [Login PACK](#14-login-pack)
   5. [Welcome](#15-welcome)
   6. [Switch from HTTP to the raw stream](#16-switch-from-http-to-the-raw-stream)
2. [PACK binary format](#2-pack-binary-format)
3. [HTTP layer](#3-http-layer)
4. [Password hashing](#4-password-hashing)
5. [Data channel](#5-data-channel)
6. [Additional TCP connections](#6-additional-tcp-connections)
7. [Error codes](#7-error-codes)
8. [Implementation pitfalls](#8-implementation-pitfalls)

---

## 0. Overview

```
TCP connect (direct, or through an HTTP CONNECT proxy)
 -> TLS handshake (SNI = server host name)
 -> [HTTP] POST /vpnsvc/connect.cgi  (signature: GIF watermark or "VPNCONNECT")
 <- [HTTP] 200 OK + PACK(Hello: hello/version/build/random)
 -> [HTTP] POST /vpnsvc/vpn.cgi      PACK(method="login", ...)
 <- [HTTP] 200 OK + PACK(Welcome or error)
 ==== HTTP ends here. The same TLS stream switches to the raw block format (section 5) ====
```

Two HTTP/1.1 keep-alive request/response exchanges run over a single TLS
connection, and raw data follows immediately after the second one.
(`Cedar/Protocol.c:ClientConnect`)

---

## 1. Connection sequence

### 1.1 TCP, proxy and TLS

**Direct connection.** Open a TCP connection to `host:port` (the defaults are
443, 992, 1194 or 5555).

**HTTP proxy** (`Mayaqua/Proxy.c:BindProxyHttpConnect`). After connecting to the
proxy, send:

```
CONNECT <host>:<port> HTTP/1.0\r\n
User-Agent: Mozilla/5.0 (Windows NT 6.3; WOW64; rv:29.0) Gecko/20100101 Firefox/29.0\r\n
Host: <host>\r\n
Content-Length: 0\r\n
Proxy-Connection: Keep-Alive\r\n
Pragma: no-cache\r\n
Proxy-Authorization: Basic base64(user:pass)\r\n   <- only when both user and pass are non-empty
\r\n
```

- IPv6 literals are written as `[addr]:port`. Anything from a `/` onwards in the
  host name is cut off.
- Response: if the first token of the status line is 8 characters long and
  starts with `HTTP/1.`, the second token is parsed as a number. 2xx means
  success; 401, 403 and 407 map to `ERR_PROXY_AUTH_FAILED`; anything else is a
  failure. Response headers are read and discarded up to the empty line (no
  body is read).
- The proxy step times out after 4 seconds
  (`Mayaqua/Proxy.h:PROXY_CONNECTION_TIMEOUT`).

**resecon:** the `CONNECT` request carries the same headers except
`User-Agent`, which is not sent. The status check only requires the first token
to start with `HTTP/1.` and the code to start with `2`; 401/403/407 are reported
as a proxy authentication failure. There is no separate 4-second proxy timeout:
one timeout (15 seconds by default) covers TCP connect, proxy and TLS handshake.
The proxy response is read one byte at a time so that no byte after the header
is consumed before TLS starts (`internal/transport/dial.go:httpConnect`).

**TLS.** Start TLS as a client on that socket, with SNI set to the target server
name (`Cedar/Protocol.c:ClientConnectToServer` ->
`StartSSLEx3(..., c->ServerName, ...)`). No client certificate is sent (none is
needed for password or anonymous authentication).

- The socket timeout from the handshake until the Welcome is received is 15
  seconds (`Cedar/Cedar.h:CONNECTING_TIMEOUT`).
- The server certificate is usually self-signed. The upstream client either asks
  the user or compares it with a registered certificate
  (`Cedar/Protocol.c:ClientCheckServerCert`). In Go this requires
  `InsecureSkipVerify` plus a custom fingerprint comparison.

**resecon:** by default the server certificate is verified against the OS trust
store. A SHA-256 pin of the leaf certificate's DER (`PinSHA256`) switches to
`InsecureSkipVerify` with a fingerprint check in `VerifyConnection`; an explicit
`InsecureSkipVerify` option disables verification entirely
(`internal/transport/dial.go:Dial`).

### 1.2 Signature upload

(`Cedar/Protocol.c:ClientUploadSignature`)

```
POST /vpnsvc/connect.cgi HTTP/1.1\r\n
Host: <target IP address as a string (the proxy's IP when going through a proxy; the server ignores it)>\r\n
Content-Type: image/jpeg\r\n
Connection: Keep-Alive\r\n
Content-Length: <body length>\r\n
\r\n
<body>
```

- Upstream body: `WaterMark` (`Cedar/WaterMark.c`, a fixed 1411-byte binary
  starting with `GIF89a`) followed by 0 to 1999 random bytes.
- **The server also accepts, as an alternative, a body that is exactly the ASCII
  string `VPNCONNECT`** (10 bytes, no NUL) (`Cedar/Protocol.c:ServerDownloadSignature`,
  `Mayaqua/HTTP.h:HTTP_VPN_TARGET_POSTDATA`). A Go implementation can use this
  and avoid embedding the watermark.
  - Server acceptance rule: the path is `/vpnsvc/connect.cgi` (case-insensitive)
    and either `len == 10 && body == "VPNCONNECT"`, or
    `1411 <= len <= 1411+2000` and the first 1411 bytes match the watermark.
  - Older servers (from before this alternative was added) may reject
    `VPNCONNECT` (inferred). For maximum compatibility, send the watermark.
- The HTTP response to this request is the Hello itself (there is no separate
  response to the signature).

**resecon:** sends `VPNCONNECT` instead of the watermark. The request uses the
same header set as section 3.1 (`Date`, `Host`, `Keep-Alive`, `Connection`,
`Content-Type: image/jpeg`, `Content-Length`); `Host` is the IP of the TCP peer,
which is the proxy when one is used (`internal/proto/client.go:Handshake`).

### 1.3 Hello

(`Cedar/Protocol.c:ClientDownloadHello`, `GetHello` / `PackHello`)

The body of the HTTP response (in the form shown in section 3.2) is a PACK:

| Name | Type | Contents |
|---|---|---|
| `hello` | STR | Server product string (e.g. `"SoftEther VPN Server Developer Edition"`) |
| `version` | INT | Server version (e.g. 502 = 5.02) |
| `build` | INT | Server build (e.g. 5187) |
| `random` | DATA (exactly 20 bytes) | Challenge used for password hashing |
| `pencore` | DATA | Dummy random padding (ignored) |

- If `error` (INT) is non-zero, the connection ends with that error. A missing
  `hello`, or a `random` that is not 20 bytes, gives `ERR_SERVER_IS_NOT_VPN` (2).
  A non-200 HTTP status or a mismatched `Content-Type` is treated the same way.

### 1.4 Login PACK

(`Cedar/Protocol.c:ClientUploadAuth`, `PackLoginWithPassword`,
`PackLoginWithAnonymous`, `PackAddClientVersion`)

Send the following with `POST /vpnsvc/vpn.cgi` (section 3.1). The server side
parses it in `Cedar/Protocol.c:ServerAccept`.

**Required by the server** (missing means failure):

| Name | Type | Value |
|---|---|---|
| `method` | STR | `"login"` (missing -> `ERR_PROTOCOL_ERROR`) |
| `hubname` | STR | Virtual HUB name (missing -> `ERR_PROTOCOL_ERROR`; nonexistent -> `ERR_HUB_NOT_FOUND`) |
| `username` | STR | User name (required even for anonymous; missing -> `ERR_PROTOCOL_ERROR`) |
| `authtype` | INT | 0 = anonymous, 1 = password (2 = plain password, for RADIUS / NT domain users) |
| `secure_password` | DATA 20 | Required when `authtype=1`. See section 4. Wrong size -> authentication failure |
| `plain_password` | STR | Required when `authtype=2`. The password is sent as is (it is encrypted on the wire by TLS). The server checks it against RADIUS / the NT domain (`Cedar/Protocol.c:PackLoginWithPlainPassword`) |

**resecon:** RADIUS / NT domain users are supported with `authtype=2` and
`plain_password`; password users use `authtype=1` and `secure_password`
(`internal/proto/client.go:loginPack`).

**Required in practice** (omitted fields are read as INT 0, which changes behavior):

| Name | Type | Recommended | If omitted |
|---|---|---|---|
| `use_encrypt` | INT | **1** | 0 = the data channel leaves TLS and runs in clear text (section 5.5) |
| `max_connection` | INT | **1** | 0 -> corrected to 1 by the server |
| `use_compress` | INT | 0 | 0 |
| `half_connection` | INT | **0** | 0 |
| `qos` | INT (bool) | **0** | 0. With 1, the server raises `max_connection` to 2 or more |

**resecon:** sends exactly the recommended values above, plus `protocol=0`.

**Optional** (sent by the upstream client, used for logging and display). The
`client_ver` and `client_build` values below are the ones resecon sends; the
upstream 5.x client sends its own build number:

| Name | Type | Value |
|---|---|---|
| `client_str` | STR | `"SoftEther VPN Client Developer Edition"` (`src/GlobalConst.h:CEDAR_CLIENT_STR`). **Containing "server" or "bridge" makes the session be treated as a bridge** (case-insensitive substring match) |
| `client_ver` | INT | 442 (= MAJOR*100+MINOR; same as the official stable 4.42 client) |
| `client_build` | INT | 9798 (same as the official stable 4.42 client). 5.x builds such as 5187 are numerically lower than 4.x builds, so they fail with `ERR_VERSION_INVALID` (87) against a HUB's `ClientMinimumRequiredBuild`, and against the "build lower than 6560" check applied by the `NoSavePassword` / `AutoDisconnect` policies. Builds below 5180 also trigger a "not recommended" warning |
| `hello` | STR | Same as `client_str` (the server overwrites the client name with this one; `"Unknown"` if absent) |
| `version` / `build` | INT | Same as `client_ver` / `client_build` |
| `protocol` | INT | 0 (TCP). The server ignores it and always assumes TCP (`GetProtocolFromPack`) |
| `client_id` | INT | 0 |
| `require_bridge_routing_mode` / `require_monitor_mode` | INT (bool) | 0 / 0 |
| `support_bulk_on_rudp`, `support_hmac_on_bulk_of_rudp`, `support_udp_recovery` | INT (bool) | 1 (for R-UDP; irrelevant over TCP; 0 also works) |
| `rudp_bulk_max_version` | INT | 2 (same as above) |
| `unique_id` | DATA 20 | Machine-specific SHA-1 (`GenerateMachineUniqueHash`). Any stable 20 bytes will do |
| `branded_ctos` | STR | Branded builds only. Normally not sent |
| `pencore` | DATA | 0 to 999 bytes of dummy random data (section 3.3) |
| `use_udp_acceleration` and related | - | **Do not send** when UDP acceleration is not used |

**resecon:** announces itself as client version 442, build 9798 (in `client_ver`
/ `client_build` and `version` / `build`) rather than the 5.x build of the
upstream source, for the reasons given in the `client_build` row. It sends
`client_str` and `hello` = `"resecon SoftEther Compatible Client"` (which
contains neither "server" nor "bridge"), `client_id=0`, and `unique_id` from the
configuration or 20 random bytes per connection. It sends no R-UDP fields, no
`pencore`, no NODE_INFO and no WinVer fields.

**NODE_INFO** (`Cedar/Admin.c:OutRpcNodeInfo`; all optional, used for display in
server logs):

| Type | Fields |
|---|---|
| STR | `ClientProductName`, `ServerProductName`, `ClientOsName`, `ClientOsVer`, `ClientOsProductId`, `ClientHostname`, `ServerHostname`, `ProxyHostname`, `HubName` |
| DATA 16 | `UniqueId` |
| INT | `ClientProductVer`, `ClientProductBuild`, `ServerProductVer`, `ServerProductBuild`, `ClientPort`, `ServerPort2`, `ProxyPort` |
| IP32 (section 2.4) | `ClientIpAddress`, `ServerIpAddress`, `ProxyIpAddress` |
| DATA 16 | `ClientIpAddress6`, `ServerIpAddress6`, `ProxyIpAddress6` |

Note: upstream puts byte-swapped values in the Ver/Build/Port INTs
(`CreateNodeInfo` stores values already passed through `Endian32`, which are
then written big-endian again; e.g. 502 -> `0xF6010000`). They are only for
display, so there is no need to reproduce this exactly.

**WinVer** (`Cedar/Admin.c:OutRpcWinVer`, optional): `V_IsWindows`, `V_IsNT`,
`V_IsServer`, `V_IsBeta` (INT bool), `V_VerMajor`, `V_VerMinor`, `V_Build`,
`V_ServicePack` (INT), `V_Title` (STR).

### 1.5 Welcome

(`Cedar/Protocol.c:ClientConnect`, `ParseWelcomeFromPack`,
`GetSessionKeyFromPack`; server side `PackWelcome`)

Evaluate the PACK in the HTTP response body in this order:

1. A PACK with `noop` (INT) == 2 is discarded; wait for the next response
   (section 3.2).
2. `error` (INT) != 0 -> failure. `no_save_password` (INT bool) is included too.
3. `Redirect` (INT) != 0 -> cluster redirect (section 8, item 10).
4. Otherwise success. Read the following fields:

| Name | Type | Required | Meaning |
|---|---|---|---|
| `session_name` | STR | yes | Session name (e.g. `"SID-USER-1"`). Missing -> protocol error |
| `connection_name` | STR | yes | Connection name (e.g. `"CID-12"`) |
| `session_key` | DATA 20 | yes | Key for additional connections. Not 20 bytes -> error |
| `session_key_32` | INT | | 32-bit session key |
| `max_connection` | INT | | Allowed number of TCP connections. The client uses min(this, its own request, 32), at least 1 |
| `use_encrypt` | INT | | 1 = data stays on TLS, 0 = data leaves TLS in clear text (section 5.5) |
| `use_compress` | INT | | 1 = blocks are zlib-compressed (should be 0 here, since 0 was requested) |
| `half_connection` | INT | | 1 = half-duplex connections (0 here) |
| `timeout` | INT | | **Milliseconds**. 5000 to 60000, default 30000. Used for the keep-alive interval and the idle disconnect |
| `qos` | INT | | VoIP / QoS |
| `is_azure_session` | INT | | Connected through VPN Azure |
| `vlan_id` | INT | | Assigned VLAN |
| `no_send_signature` | INT bool | | Only stored by the upstream client (effectively unused over TCP) |
| `enable_udp_recovery` | INT bool | | For R-UDP |
| `Msg` | DATA | | Server message in UTF-8 (no NUL). Show it to the user when non-empty |
| `policy:*` | INT | | Policies (`policy:Access`, `policy:MaxConnection`, `policy:TimeOut`, `policy:Ver3`, ...; `Cedar/Protocol.c:PackGetPolicy`) |
| `branded_cfroms` | STR | | Branded builds only |
| `use_udp_acceleration` and related | | | Not sent unless the client requested them |

**resecon:** accepts up to 30 `noop` responses, resetting the 15-second deadline
after each one. A `Redirect` is reported as unsupported. The session is refused
if the Welcome has `use_encrypt=0` or `use_compress=1`. `max_connection` is
clamped to at least 1, and a `timeout` of 0 is replaced by 30 seconds
(`internal/proto/client.go:parseWelcome`).

### 1.6 Switch from HTTP to the raw stream

- Starting **with the byte right after** the Welcome HTTP body
  (`Content-Length` bytes), the same TLS stream carries the block format of
  section 5 (client: `ClientConnect` -> `StartTunnelingMode`; server:
  `ServerAccept` calls `StartTunnelingMode` right after `HttpServerSend`).
- There is no further HTTP or handshake. The server starts sending keep-alives
  and data right away, so the `bufio.Reader` used to read HTTP must be reused
  for the raw stream (do not discard what it has already buffered).

**resecon:** the same `bufio.Reader` is handed from `readPackResponse` to the
`Session` (`internal/proto/client.go`, `internal/proto/session.go`).

---

## 2. PACK binary format

(`Mayaqua/Pack.c:WritePack` / `ReadPack` / `WriteElement` / `ReadElement` /
`WriteValue` / `ReadValue`, `Mayaqua/Memory.c:WriteBufStr` / `ReadBufStr` /
`WriteBufInt`)

### 2.1 Structure

All integers are **big-endian**.

```
PACK    := u32 num_elements, ELEMENT * num_elements
ELEMENT := u32 name_len_plus_1, name[name_len_plus_1 - 1] (no NUL),
           u32 type, u32 num_values, VALUE * num_values
```

- **Name length quirk:** the value written is `strlen(name)+1`, but only
  `strlen(name)` bytes follow (the terminating NUL is not written). The reader
  reads the value minus 1 bytes. A length of 0 is invalid.
- Names are at most 63 characters (`MAX_ELEMENT_NAME_LEN`). Longer names are
  truncated (the excess is skipped).
- Name matching is **case-insensitive** (`ComparePackName` uses `StrCmpi`). Two
  elements with the same name (ignoring case) make `AddElement` fail, and **the
  whole PACK fails to parse**.
- An element with `num_values == 0` also makes `AddElement` fail, so the whole
  PACK fails.
- On lookup the type must match too (type check in `GetElement`). For example,
  if `use_encrypt` is sent as INT64, the server reads it as 0.

### 2.2 Value types

| type | Name | VALUE encoding |
|---|---|---|
| 0 | INT | u32 |
| 1 | DATA | u32 size, bytes[size] |
| 2 | STR | u32 len (= strlen, **no +1**), bytes[len] (no NUL) |
| 3 | UNISTR | u32 size (= UTF-8 byte length **+1**), bytes[size] (includes one trailing NUL byte) |
| 4 | INT64 | u64 |

- A bool is an INT 0/1 (`PackAddBool`).
- STR holds raw ANSI / UTF-8 bytes.

### 2.3 Arrays

An element carries `num_values` VALUEs in a row (all of the same type), e.g. the
`Port` field of a redirect. A single value has `num_values=1`.

### 2.4 IP addresses

(`Mayaqua/Pack.c:PackAddIpEx2`; only used in NODE_INFO and similar)

A name `X` expands to four elements: `X@ipv6_bool` (INT 0/1), `X@ipv6_array`
(DATA 16; IPv4 is stored as `::ffff:a.b.c.d`), `X@ipv6_scope_id` (INT), and `X`
(INT).

The INT `X` is "the four IPv4 octets read as a little-endian value", written
big-endian, so the octets appear reversed on the wire
(192.168.0.1 -> `01 00 A8 C0`).

### 2.5 Size limits

- Elements <= 262144 (64-bit) / 131072 (32-bit); values per element <=
  262144 / 65536; DATA <= 384 MiB / 96 MiB (`Mayaqua/Pack.h`).
- **The limit that matters over HTTP:** the server accepts client PACKs of at
  most 65536 bytes (`Mayaqua/HTTP.h:HTTP_PACK_MAX_SIZE`, `HttpServerRecvEx`). On
  the client side, received PACKs may be up to `MAX_PACK_SIZE` (512 MiB).

**resecon:** uses the 64-bit limits, rejects zero-length names, zero-value
elements and case-insensitive duplicates, truncates names to 63 bytes, and
accepts response bodies up to 512 MiB (`internal/proto/pack.go`).

---

## 3. HTTP layer

(`Mayaqua/HTTP.c`)

### 3.1 Client to server

(`HttpClientSend`, `PostHttp`)

```
POST /vpnsvc/vpn.cgi HTTP/1.1\r\n
Date: <RFC 1123 date>\r\n
Host: <remote IP address as a string>\r\n
Keep-Alive: timeout=15; max=19\r\n
Connection: Keep-Alive\r\n
Content-Type: application/octet-stream\r\n
Content-Length: <PACK length in bytes>\r\n
\r\n
<PACK>
```

Server checks (`HttpServerRecvEx`): method `POST`, path `/vpnsvc/vpn.cgi`,
version `HTTP/1.1` (all case-insensitive), `Content-Type` exactly
`application/octet-stream` (no parameters allowed), and
`0 < Content-Length <= 65536`. A violation gets a 4xx response and a disconnect.
`Date`, `Host` and `Keep-Alive` are not checked.

### 3.2 Server to client

(`HttpServerSend`, `HttpClientRecv`)

```
HTTP/1.1 200 OK\r\n
Date: ...\r\n
Keep-Alive: timeout=15; max=19\r\n
Connection: Keep-Alive\r\n
Content-Type: application/octet-stream\r\n
Content-Length: N\r\n
\r\n
<PACK>
```

Upstream client checks: the first token of the status line is `HTTP/1.1`, the
second is `200`, `Content-Type` is `application/octet-stream`, and
`0 < Content-Length`. Note that errors are also returned as HTTP 200 with a PACK
containing `error` (the HTTP status does not distinguish them).

- **NOOP:** if the PACK's `noop` (INT) is 2 (`NOOP_IGNORE`), discard it and wait
  for the next response. At most 30 per session (`MAX_NOOP_PER_SESSION`). The
  server sends these when RADIUS authentication takes a long time
  (`Cedar/Radius.c` -> `ServerUploadNoop`).
- Header lines are LF-terminated; a trailing CR is stripped
  (`Mayaqua/Network.c:RecvLine`). At most 4096 bytes per line. Header names are
  matched case-insensitively.

**resecon:** parses responses with Go's `net/http.ReadResponse`, requires status
200 and `0 < Content-Length <= 512 MiB`, and reads exactly `Content-Length`
bytes. It does not check `Content-Type`.

### 3.3 Dummy random padding

(`Mayaqua/Network.c:CreateDummyValue`)

Every PACK sent (by both client and server) gets a `pencore` element (DATA,
`rand() % 1000` random bytes) added before serialization. Receivers ignore it,
so **it can be omitted**. If you add it, keep the size limit (65536) in mind.

---

## 4. Password hashing

- **HashPassword** (`Cedar/Account.c:HashPassword`):
  `hashed = SHA0( password_bytes || ToUpper(username_bytes) )`. **Password
  first, user name second**; only the user name is uppercased (the password is
  case-sensitive). No NUL is included. Uppercasing is byte by byte, ASCII `a-z`
  only (`Mayaqua/Str.c:StrUpper` -> `ToUpper`). The result is 20 bytes.
  - The byte representation of non-ASCII characters depends on the upstream
    client's character encoding (UTF-8 on Unix-like systems, inferred).
- **SecurePassword** (`Cedar/Sam.c:SecurePassword`):
  `secure_password = SHA0( hashed(20) || random(20, the Hello random) )`.
- Server verification (`Cedar/Sam.c:SamAuthUserByPassword`): the same
  computation from the stored `HashedKey`, then a comparison.
- **SHA-0 definition** (`Mayaqua/Encrypt.c:MY_SHA0_Transform`): padding,
  initial values, round functions and constants are identical to SHA-1. The only
  difference is the message schedule
  `W[t] = W[t-3] ^ W[t-8] ^ W[t-14] ^ W[t-16]`, which has **no 1-bit left
  rotation**. The Go standard library does not provide it, so it has to be
  implemented.
- Anonymous authentication needs no `secure_password`. Note that the server
  **always tries anonymous authentication first** (`SamAuthUserByAnonymous`)
  regardless of `authtype`, so an anonymous user name gets in whatever the
  password.

**resecon:** implements this in `internal/proto/password.go` and
`internal/proto/sha0.go`. Passwords and user names are encoded as UTF-8 (Go
strings).

---

## 5. Data channel

(`Cedar/Connection.c`)

### 5.1 Block format

(`ConnectionSend` / `ConnectionReceive`, modes 0 to 4)

All fields are big-endian u32.

```
Data:       u32 num_blocks (1..), { u32 size, bytes[size] } * num_blocks
Keep-alive: u32 0xFFFFFFFF, u32 size (0..512), bytes[size]
```

- Each block holds **one Ethernet frame** (starting at the destination MAC; no
  FCS, no preamble). Only when `use_compress=1` is it zlib-compressed.
- On receive: if the leading u32 is 0, do nothing (move on to the next u32). If
  it is `0xFFFFFFFF`, it is a keep-alive. Anything else is a block count. A block
  of size 0 is empty and can be skipped.
- Several frames can be sent together under one `num_blocks` header.

**resecon:** batches at most 256 frames per header
(`internal/proto/session.go:WriteFrames`).

### 5.2 Maximum frame size

- `MAX_PACKET_SIZE` = 1600 (`Cedar/Cedar.h`). The receiver **disconnects** when
  size > 3200 and drops the block when 1600 < size <= 3200. Send frames of at
  most 1600 bytes (a normal 1500-byte MTU plus the 14-byte Ethernet header
  [+ 4 for VLAN] fits).

### 5.3 Keep-alive

(`Cedar/Connection.c:SendKeepAlive`, `GenNextKeepAliveSpan`)

- Format: magic `0xFFFFFFFF`, size = `rand() % 512` (0 to 511), random payload
  (only with UDP acceleration does NAT-T information go at the start; not
  relevant here). The receiver disconnects when size > 512.
- Send interval: with `a` = `timeout` from the Welcome (ms),
  `max(rand() % (a/2), a/5)`, i.e. **random between a/5 and a/2**. With the
  default 30000 ms that is 6 to 15 seconds. Sending a data block also pushes the
  timer back. The server sends keep-alives the same way.
- Idle timeout: when `timeout` ms pass without receiving data or a keep-alive,
  that TCP connection is closed (the `SOCK_LATER` branch of `ConnectionReceive`;
  `Session.c:SessionMain` uses the same value for the session timeout ->
  `ERR_SESSION_TIMEOUT`). A client can likewise disconnect and reconnect when
  nothing has been received from the server for `timeout` ms.

**resecon:** sends keep-alives on the same random a/5 to a/2 schedule, but does
not push the timer back after sending data. It applies `timeout` as the read
deadline for each received block (`internal/proto/session.go`).

### 5.4 No extra encryption inside TLS

The TCP data channel has **no** additional encryption such as RC4. With
`use_encrypt=1` blocks simply go into TLS records
(`Cedar/Connection.c:TcpSockSend` / `TcpSockRecv` ->
`Mayaqua/Network.c:Send` / `Recv`). RC4 / ChaCha20 are only used for UDP
acceleration.

### 5.5 `use_encrypt=0` (important)

`TcpSockSend` / `TcpSockRecv` call `Send(sock, data, size, s->UseEncrypt)`. With
`UseEncrypt=false` they bypass SSL and **read and write clear text directly on
the underlying TCP socket**. In other words, after the Welcome the blocks flow
in clear text over TCP, bypassing the TLS layer (the TLS session is just
abandoned, without `close_notify`). Following this with Go's `crypto/tls` is
awkward, so **always send `use_encrypt=1`**. The server adopts the client's
value as is (`ServerAccept` does `use_encrypt = PackGetInt(p, "use_encrypt")`).

---

## 6. Additional TCP connections

(`max_connection` > 1; for future use.)
(`Cedar/Protocol.c:ClientAdditionalConnect`, `ClientUploadAuth2`,
`PackAdditionalConnect`; `Session.c:ClientAdditionalConnectChance`)

- Open a new TCP+TLS connection. Everything up to receiving the Hello (sections
  1.2 and 1.3) is the same.
- Instead of the login, POST `method="additional_connect"` (STR), `session_key`
  (DATA 20, from the Welcome) and `client_str` / `client_ver` / `client_build`.
- Response PACK: `error` (0 means success; 13 or 14 means the whole session must
  be re-established) and `direction` (INT: 0 = both ways, 1 = server to client
  only, 2 = client to server only; non-zero only with `half_connection`).
- From then on that socket also uses the section 5 block format. Frames are
  spread over any of the sockets, with no ordering guarantee. Upstream adds one
  connection every `AdditionalConnectionInterval` seconds.
- Note: the upstream client times the session out when "number of TCP
  connections < MaxConnection" persists for a while (`Session.c:SessionMain`).
  To run with a single connection, request `max_connection=1`, with `qos=0` and
  `half_connection=0`.

**resecon:** does not implement additional connections.

---

## 7. Error codes

(`Cedar/Cedar.h`)

| Value | Name | Typical cause |
|---|---|---|
| 0 | `ERR_NO_ERROR` | Success |
| 1 | `ERR_CONNECT_FAILED` | TCP connection failed |
| 2 | `ERR_SERVER_IS_NOT_VPN` | No Hello / TLS failure |
| 3 | `ERR_DISCONNECTED` | Disconnected midway |
| 4 | `ERR_PROTOCOL_ERROR` | Missing `method` / `hubname` / `username`, invalid Welcome |
| 7 | `ERR_AUTHTYPE_NOT_SUPPORTED` | `authtype` does not match the user's authentication method |
| 8 | `ERR_HUB_NOT_FOUND` | HUB does not exist |
| 9 | `ERR_AUTH_FAILED` | Wrong user name or password |
| 10 | `ERR_HUB_STOPPING` | HUB is stopping |
| 11 | `ERR_SESSION_REMOVED` | Session deleted by an administrator |
| 12 | `ERR_ACCESS_DENIED` | Access denied (policy, etc.) |
| 13 | `ERR_SESSION_TIMEOUT` | Session timed out |
| 14 | `ERR_INVALID_PROTOCOL` | Invalid protocol |
| 15 | `ERR_TOO_MANY_CONNECTION` | Too many connections |
| 16 | `ERR_HUB_IS_BUSY` | HUB session limit reached |
| 17 / 18 / 19 | `ERR_PROXY_CONNECT_FAILED` / `ERR_PROXY_ERROR` / `ERR_PROXY_AUTH_FAILED` | Proxy-related |
| 20 | `ERR_TOO_MANY_USER_SESSION` | Per-user concurrent login limit reached |
| 23 | `ERR_INTERNAL_ERROR` | Internal error |
| 33 | `ERR_NOT_SUPPORTED` | Server does not accept VPN client connections |
| 63 | `ERR_TOO_MANY_USER` | Server user limit reached |
| 85 | `ERR_CERT_NOT_TRUSTED` | Server certificate not trusted (client-side check) |
| 105 | `ERR_SERVER_CANT_ACCEPT` | Communication disabled on the HUB, etc. |
| 106 | `ERR_SERVER_CERT_EXPIRES` | Server certificate expired (client-side check) |
| 109 | `ERR_IP_ADDRESS_DENIED` | Source IP denied by the access control list |
| 149 | `ERR_HOSTNAME_MISMATCH` | Certificate host name mismatch (client-side check) |

`ERR_VERSION_INVALID` (87) is mentioned in section 1.4.

---

## 8. Implementation pitfalls

1. **`qos` / `half_connection` / `max_connection`:** the upstream client sends
   `qos=1` (`DisableQoS=false` is the default), so copying it makes the server
   raise `max_connection` to 2 or more. A single-TCP implementation must
   explicitly send `qos=0, half_connection=0, max_connection=1` (the
   `max_connection` adjustment in `Cedar/Protocol.c:ServerAccept`).
2. **`use_encrypt=0` bypasses TLS** (section 5.5). Always use 1. Omitting it also
   counts as 0, so always send it.
3. **PACK name length +1 and the STR / UNISTR asymmetry:** names write
   "length+1, no NUL"; STR writes "length as is, no NUL"; UNISTR writes
   "length+1, with the NUL".
4. **A duplicate element name (ignoring case) or an element with zero values
   makes the whole PACK be rejected.** An element of the wrong type is treated
   as missing.
5. **Read-ahead buffer after the Welcome:** whatever remains in the reader used
   for HTTP parsing already belongs to the data channel (section 1.6). Read
   exactly `Content-Length` bytes.
6. Errors come back as HTTP 200 with `error`. Skip PACKs with `noop==2`
   (section 3.2).
7. The Welcome `timeout` is in milliseconds. Unless keep-alives are sent at
   intervals shorter than half of it, the server disconnects.
8. HashPassword is SHA-0 (not SHA-1) over "password + uppercased user name", in
   that order. Only ASCII is uppercased in the user name.
9. Do not put "server" or "bridge" (case-insensitive) in `client_str` (the
   session would be treated as a bridge).
10. **Cluster redirect:** when the Welcome contains `Redirect` (INT) = 1, read
    `Ip` (IP32 format, section 2.4), `Port` (INT array; use the current port if
    present, otherwise the first one), `Ticket` (DATA 20) and `Cert` (DATA,
    X.509 DER). Then POST one empty PACK (only `pencore`), disconnect, reconnect
    to the given target and send the login PACK with `authtype=99`
    (`AUTHTYPE_TICKET`) + `ticket` (DATA 20) + `method` / `hubname` /
    `username`. The target's certificate must match `Cert` (around the
    `REDIRECTED` label in `Cedar/Protocol.c:ClientConnect`). A standalone server
    never sends this. **resecon:** not supported yet; a redirect ends the
    connection with an error.
11. The HTTP response to the signature is the Hello itself, so do not wait for a
    separate response after sending the signature.
12. The server accepts PACKs of at most 65536 bytes. If you add `pencore`, keep
    the total below that.
