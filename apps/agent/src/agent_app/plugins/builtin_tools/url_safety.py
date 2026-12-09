"""view_image 远程抓取的 SSRF 防护。

规则参照 Hermes ``tools/url_safety.py``：解析主机的全部地址，命中私网、回环、
链路本地、保留、组播、未指定或 CGNAT 地址即拒绝；云元数据地址无条件拒绝；
每一跳重定向都重新校验，并限制重定向次数。

连接层防 DNS rebinding：建连时由 :func:`_checked_addresses` 解析一次并校验，
随后直接连接这些已校验的 IP（TLS 仍按原主机名做 SNI 和证书校验），
并再次核对 ``getpeername()``。环境代理被禁用，避免由代理替我们解析主机。
"""

from __future__ import annotations

import http.client
import ipaddress
import socket
from collections.abc import Callable
from typing import Any
from urllib.parse import urljoin, urlsplit
from urllib.request import (
    HTTPError,
    HTTPErrorProcessor,
    HTTPHandler,
    HTTPSHandler,
    OpenerDirector,
    ProxyHandler,
    Request,
)

MAX_REDIRECTS = 5

_BLOCKED_HOSTNAMES = frozenset(
    {"metadata.google.internal", "metadata.goog", "localhost"}
)
_METADATA_IPS = frozenset(
    ipaddress.ip_address(value)
    for value in (
        "169.254.169.254",
        "169.254.170.2",
        "169.254.169.253",
        "100.100.100.200",
        "fd00:ec2::254",
    )
)
_LINK_LOCAL_V4 = ipaddress.ip_network("169.254.0.0/16")
_CGNAT_NETWORK = ipaddress.ip_network("100.64.0.0/10")

Resolver = Callable[[str, int], list[str]]


class UnsafeUrlError(ValueError):
    """URL 指向不允许访问的地址。"""


def _resolve(host: str, port: int) -> list[str]:
    infos = socket.getaddrinfo(host, port, socket.AF_UNSPEC, socket.SOCK_STREAM)
    return [str(info[4][0]).split("%", 1)[0] for info in infos]


def _embedded_ipv4(ip: ipaddress.IPv6Address) -> ipaddress.IPv4Address | None:
    if ip.ipv4_mapped is not None:
        return ip.ipv4_mapped
    # RFC 2765 ::ffff:0:a.b.c.d
    if int(ip) >> 32 == 0xFFFF0000:
        return ipaddress.IPv4Address(int(ip) & 0xFFFFFFFF)
    return None


def _always_blocked(ip: ipaddress.IPv4Address | ipaddress.IPv6Address) -> bool:
    return ip in _METADATA_IPS or (ip.version == 4 and ip in _LINK_LOCAL_V4)


def _is_private(ip: ipaddress.IPv4Address | ipaddress.IPv6Address) -> bool:
    return (
        ip.is_private
        or ip.is_loopback
        or ip.is_link_local
        or ip.is_reserved
        or ip.is_multicast
        or ip.is_unspecified
        or (ip.version == 4 and ip in _CGNAT_NETWORK)
    )


def check_url(
    url: str,
    *,
    allow_private: bool = False,
    resolver: Resolver | None = None,
) -> None:
    """校验 URL；不安全时抛出 :class:`UnsafeUrlError`。"""

    parts = urlsplit(url)
    if parts.scheme not in {"http", "https"} or not parts.hostname:
        raise UnsafeUrlError("url must be an absolute http(s) address")
    if parts.username or parts.password:
        raise UnsafeUrlError("url must not contain credentials")
    try:
        host = parts.hostname.encode("idna").decode("ascii").lower().rstrip(".")
        port = parts.port or (443 if parts.scheme == "https" else 80)
    except (UnicodeError, ValueError) as error:
        raise UnsafeUrlError(f"url host is invalid: {error}") from error
    if host in _BLOCKED_HOSTNAMES and (host != "localhost" or not allow_private):
        raise UnsafeUrlError(f"url host is not allowed: {host}")
    _checked_addresses(host, port, allow_private=allow_private, resolver=resolver)


def _check_address(address: str, *, allow_private: bool) -> None:
    try:
        ip = ipaddress.ip_address(address.split("%", 1)[0])
    except ValueError as error:
        raise UnsafeUrlError(f"url resolved to an invalid address: {address}") from error
    candidates = [ip]
    if ip.version == 6:
        embedded = _embedded_ipv4(ip)
        if embedded is not None:
            candidates.append(embedded)
    for candidate in candidates:
        if _always_blocked(candidate):
            raise UnsafeUrlError(
                f"url resolves to a cloud metadata address: {candidate}"
            )
        if not allow_private and _is_private(candidate):
            raise UnsafeUrlError(f"url resolves to a private address: {candidate}")


def _checked_addresses(
    host: str, port: int, *, allow_private: bool, resolver: Resolver | None
) -> list[str]:
    """解析主机并校验全部地址；任一地址不安全即拒绝。"""

    try:
        addresses = (resolver or _resolve)(host, port)
    except OSError as error:
        raise UnsafeUrlError(f"url host cannot be resolved: {host}") from error
    if not addresses:
        raise UnsafeUrlError(f"url host cannot be resolved: {host}")
    for address in addresses:
        _check_address(address, allow_private=allow_private)
    return addresses


def _pinned_connect(allow_private: bool, resolver: Resolver | None) -> Callable[..., socket.socket]:
    def connect(
        address: tuple[str, int], timeout: Any = socket._GLOBAL_DEFAULT_TIMEOUT, source_address: Any = None
    ) -> socket.socket:
        host, port = address
        if host.lower().rstrip(".") in _BLOCKED_HOSTNAMES and (
            host.lower() != "localhost" or not allow_private
        ):
            raise UnsafeUrlError(f"url host is not allowed: {host}")
        last_error: OSError | None = None
        for ip in _checked_addresses(
            host, port, allow_private=allow_private, resolver=resolver
        ):
            try:
                sock = socket.create_connection((ip, port), timeout, source_address)
            except OSError as error:
                last_error = error
                continue
            try:
                _check_address(str(sock.getpeername()[0]), allow_private=allow_private)
            except UnsafeUrlError:
                sock.close()
                raise
            return sock
        raise last_error or OSError(f"could not connect to {host}")

    return connect


def _pinned_class(base: type[http.client.HTTPConnection], connect: Callable[..., socket.socket]) -> type:
    class PinnedConnection(base):  # type: ignore[misc, valid-type]
        def __init__(self, *args: Any, **kwargs: Any) -> None:
            super().__init__(*args, **kwargs)
            self._create_connection = connect

    return PinnedConnection


class _PinnedHTTPHandler(HTTPHandler):
    def __init__(self, connect: Callable[..., socket.socket]) -> None:
        super().__init__()
        self._connection = _pinned_class(http.client.HTTPConnection, connect)

    def http_open(self, req: Request) -> Any:
        return self.do_open(self._connection, req)


class _PinnedHTTPSHandler(HTTPSHandler):
    def __init__(self, connect: Callable[..., socket.socket]) -> None:
        super().__init__()
        self._connection = _pinned_class(http.client.HTTPSConnection, connect)

    def https_open(self, req: Request) -> Any:
        return self.do_open(self._connection, req, context=self._context)


def _strict_opener(
    *, allow_private: bool, resolver: Resolver | None
) -> OpenerDirector:
    """只装 http/https 处理器：file、ftp、data 等协议没有 handler 直接失败。

    不装 cookie 处理器，也不使用默认 opener（默认会带 FileHandler/FTPHandler）。
    """

    connect = _pinned_connect(allow_private, resolver)
    opener = OpenerDirector()
    opener.add_handler(ProxyHandler({}))
    opener.add_handler(_PinnedHTTPHandler(connect))
    opener.add_handler(_PinnedHTTPSHandler(connect))
    opener.add_handler(HTTPErrorProcessor())
    opener.addheaders = []
    return opener


def _get_once(
    url: str,
    *,
    allow_private: bool,
    resolver: Resolver | None,
    max_bytes: int,
    timeout: float,
) -> tuple[int, Any, bytes]:
    """发一次 GET；不自动跟随重定向，只把状态、头和受限长度的正文交回。"""

    request = Request(url, method="GET", headers={"User-Agent": "icarus-view-image"})
    opener = _strict_opener(allow_private=allow_private, resolver=resolver)
    try:
        with opener.open(request, timeout=timeout) as response:
            return response.status, response.headers, response.read(max_bytes + 1)
    except HTTPError as error:
        if 300 <= error.code < 400:
            return error.code, error.headers or {}, b""
        raise


def fetch_image_bytes(
    url: str,
    *,
    allow_private: bool = False,
    resolver: Resolver | None = None,
    max_bytes: int = 20 * 1024 * 1024,
    timeout: float = 20.0,
    max_redirects: int = MAX_REDIRECTS,
) -> bytes:
    """手动逐跳跟随重定向的图片抓取。

    每一跳都重新做完整校验（协议、主机黑名单、全部解析地址、连接层固定 IP），
    只允许 GET，不携带 cookie 或自定义 header，并限制正文长度。
    """

    current = url
    check_url(current, allow_private=allow_private, resolver=resolver)
    for _ in range(max_redirects + 1):
        status, headers, body = _get_once(
            current,
            allow_private=allow_private,
            resolver=resolver,
            max_bytes=max_bytes,
            timeout=timeout,
        )
        if status in {301, 302, 303, 307, 308}:
            location = headers.get("Location")
            if not location:
                raise UnsafeUrlError("redirect response has no Location header")
            current = urljoin(current, str(location))
            check_url(current, allow_private=allow_private, resolver=resolver)
            continue
        if status != 200:
            raise UnsafeUrlError(f"image request returned HTTP {status}")
        if len(body) > max_bytes:
            raise UnsafeUrlError("image exceeds the response size limit")
        return body
    raise UnsafeUrlError(f"url exceeded {max_redirects} redirects")
