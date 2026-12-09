"""统一的图片嗅探、解码与重编码。

入站（view_image、用户上传）和出站降级（warm 档）共用这一份实现：
- :func:`sniff_image` 按魔数识别格式，是全链路唯一的签名表；
- :func:`decode_image` 先嗅探、再按声明尺寸与帧数拦截，然后纠正方向、
  把 alpha 合成白底、丢弃 EXIF/ICC；
- :func:`encode_image` 按档位限制长边与字节，文字类图片优先无损。

保持纯函数，不碰存储和账本，方便插件与 runtime 复用。
"""

from __future__ import annotations

import io
import threading
from dataclasses import dataclass
from typing import Any

# 解码前按声明尺寸拦截解压炸弹；多帧图只取首帧，但帧数过多同样拒绝。
MAX_SOURCE_PIXELS = 40_000_000
MAX_SOURCE_FRAMES = 1000

TEXT_LIKE_COLORS = 1024
TEXT_LIKE_SAMPLE = 256
TEXT_LIKE_EDGE_RATIO = 0.01
MAX_ENCODE_ROUNDS = 12
DEFAULT_MIN_DIMENSION = 256
DEFAULT_JPEG_QUALITY = 85
DEFAULT_WEBP_QUALITY = 80


@dataclass(frozen=True)
class EncodedImage:
    data: bytes
    width: int
    height: int
    media_type: str
    lossless: bool
    resized: bool


@dataclass(frozen=True)
class ImageFormat:
    name: str
    media_type: str
    extension: str


JPEG = ImageFormat("JPEG", "image/jpeg", "jpg")
PNG = ImageFormat("PNG", "image/png", "png")
GIF = ImageFormat("GIF", "image/gif", "gif")
WEBP = ImageFormat("WEBP", "image/webp", "webp")
BMP = ImageFormat("BMP", "image/bmp", "bmp")
TIFF = ImageFormat("TIFF", "image/tiff", "tiff")
HEIC = ImageFormat("HEIC", "image/heic", "heic")
AVIF = ImageFormat("AVIF", "image/avif", "avif")

# 全链路唯一的签名表：解码前先按魔数确认格式，避免把任意字节交给解码器。
_SIGNATURES: tuple[tuple[bytes, ImageFormat], ...] = (
    (b"\xff\xd8\xff", JPEG),
    (b"\x89PNG\r\n\x1a\n", PNG),
    (b"GIF87a", GIF),
    (b"GIF89a", GIF),
    (b"BM", BMP),
    (b"II*\x00", TIFF),
    (b"MM\x00*", TIFF),
)

# 可以作为 asset 落盘并发给 Provider 的格式；BMP/TIFF/HEIC/AVIF 只能作为解码输入。
STORABLE_FORMATS = frozenset({JPEG, PNG, GIF, WEBP})


def sniff_image(data: bytes) -> ImageFormat | None:
    """按魔数识别图片格式；不认识返回 ``None``。

    HEIC/AVIF 也会被识别：解码器缺失时 :func:`decode_image` 给出安装提示，
    已安装时正常解码。
    """

    for signature, image_format in _SIGNATURES:
        if data.startswith(signature):
            return image_format
    if len(data) >= 12 and data[:4] == b"RIFF" and data[8:12] == b"WEBP":
        return WEBP
    family = _sniff_heif_family(data)
    if family == "HEIC":
        return HEIC
    if family == "AVIF":
        return AVIF
    return None


# EXIF Orientation 5–8 表示需要转 90°/270°，宽高互换。
_EXIF_ORIENTATION = 0x0112
_SWAPPED_ORIENTATIONS = frozenset({5, 6, 7, 8})


@dataclass(frozen=True)
class DecodedImage:
    image: Any
    """RGB 像素；方向已纠正、alpha 已合成白底。"""
    source_width: int
    source_height: int
    """原图按 EXIF 方向纠正后的尺寸，是 region 坐标的参照系。

    使用 ``draft_size`` 时 ``image`` 可能小于这个尺寸。
    """


def decode_image(data: bytes, *, draft_size: int | None = None) -> DecodedImage:
    """嗅探 + 防炸弹 + 解码成 RGB；方向已纠正、alpha 已合成白底。

    ``draft_size`` 允许 JPEG 解码器直接按 2 的幂缩小解码以降低峰值内存，
    结果长边不小于 ``draft_size``；需要按原图坐标裁剪时不要传。
    失败统一抛 ``ValueError``。
    """

    from PIL import Image, ImageOps, UnidentifiedImageError

    _register_optional_codecs()
    if sniff_image(data) is None:
        raise ValueError(unsupported_format_message(data))
    try:
        with Image.open(io.BytesIO(data)) as opened:
            width, height = opened.size
            if width * height > MAX_SOURCE_PIXELS:
                raise ValueError(
                    f"image is {width}x{height}; sources above "
                    f"{MAX_SOURCE_PIXELS} pixels are rejected"
                )
            frames = getattr(opened, "n_frames", 1)
            if frames > MAX_SOURCE_FRAMES:
                raise ValueError(
                    f"image has {frames} frames; at most "
                    f"{MAX_SOURCE_FRAMES} are allowed"
                )
            if _orientation(opened) in _SWAPPED_ORIENTATIONS:
                width, height = height, width
            if draft_size is not None:
                try:
                    opened.draft("RGB", (draft_size, draft_size))
                except Exception:
                    pass
            opened.load()
            image = flatten_image(ImageOps.exif_transpose(opened))
    except UnidentifiedImageError as error:
        raise ValueError(unsupported_format_message(data)) from error
    except Image.DecompressionBombError as error:
        raise ValueError(f"image rejected as a decompression bomb: {error}") from error
    except ValueError:
        raise
    except Exception as error:  # noqa: BLE001 - 统一转成可读错误
        raise ValueError(f"image could not be decoded: {error}") from error
    return DecodedImage(image=image, source_width=width, source_height=height)


def _orientation(opened: Any) -> int:
    try:
        return int(opened.getexif().get(_EXIF_ORIENTATION, 1))
    except Exception:
        return 1


def flatten_image(image: Any) -> Any:
    """转成 RGB；带 alpha（含调色板透明色、tRNS 色键）的图先合成到白底。"""

    from PIL import Image

    bands = image.getbands()
    if "A" in bands or "a" in bands or "transparency" in image.info:
        rgba = image.convert("RGBA")
        background = Image.new("RGB", rgba.size, (255, 255, 255))
        background.paste(rgba, mask=rgba.getchannel("A"))
        return background
    return image.convert("RGB")


def probe_max_dimension(path: Any) -> int | None:
    """只读文件头取长边像素；读不出来返回 ``None``（调用方按"可能是大图"处理）。"""

    from PIL import Image

    try:
        with open(path, "rb") as file:
            head = file.read(64)
        if sniff_image(head) is None:
            return None
        with Image.open(path) as opened:
            width, height = opened.size
    except Exception:
        return None
    return max(width, height)


def encode_image(
    image: Any,
    *,
    max_dimension: int,
    max_bytes: int,
    image_format: str = "jpeg",
    lossless_policy: str = "auto",
    min_dimension: int = DEFAULT_MIN_DIMENSION,
    jpeg_quality: int = DEFAULT_JPEG_QUALITY,
    webp_quality: int = DEFAULT_WEBP_QUALITY,
) -> EncodedImage:
    """把已解码的图编码到预算内；必要时逐级降分辨率。"""

    from PIL import Image

    if image_format not in {"jpeg", "webp"}:
        raise ValueError("image_format must be jpeg or webp")
    if lossless_policy not in {"auto", "always", "never"}:
        raise ValueError("lossless_policy must be auto, always or never")

    original_size = image.size
    image = _shrink(image, max_dimension)
    resized = image.size != original_size

    buffer = io.BytesIO()
    rounds = 0
    while True:
        text_like = _looks_like_text(image, lossless_policy)
        for mode, quality in _encode_modes(
            text_like, image_format, jpeg_quality, webp_quality
        ):
            buffer.seek(0)
            buffer.truncate(0)
            media_type, lossless = _encode(image, buffer, mode, quality)
            if buffer.tell() <= max_bytes:
                return EncodedImage(
                    data=buffer.getvalue(),
                    width=image.width,
                    height=image.height,
                    media_type=media_type,
                    lossless=lossless,
                    resized=resized,
                )
        rounds += 1
        longest = max(image.size)
        if longest <= min_dimension or rounds > MAX_ENCODE_ROUNDS:
            raise ValueError(
                "image cannot fit the byte budget even at the minimum size"
            )
        scale = max(0.5, min(0.85, min_dimension / longest))
        image = image.resize(
            (max(1, int(image.width * scale)), max(1, int(image.height * scale))),
            Image.LANCZOS,
        )
        resized = True


def normalize_image(
    data: bytes,
    *,
    max_dimension: int,
    max_bytes: int,
    image_format: str = "jpeg",
    lossless_policy: str = "auto",
    min_dimension: int = DEFAULT_MIN_DIMENSION,
) -> EncodedImage:
    """解码 + 重编码的一次性入口（入站路径用）。"""

    return encode_image(
        decode_image(data).image,
        max_dimension=max_dimension,
        max_bytes=max_bytes,
        image_format=image_format,
        lossless_policy=lossless_policy,
        min_dimension=min_dimension,
    )


def _shrink(image: Any, limit: int) -> Any:
    from PIL import Image

    longest = max(image.size)
    if longest <= limit:
        return image
    scale = limit / longest
    return image.resize(
        (max(1, int(image.width * scale)), max(1, int(image.height * scale))),
        Image.LANCZOS,
    )


def _looks_like_text(image: Any, policy: str) -> bool:
    if policy == "always":
        return True
    if policy == "never":
        return False
    from PIL import ImageFilter

    try:
        sample = image
        if max(sample.size) > TEXT_LIKE_SAMPLE:
            scale = TEXT_LIKE_SAMPLE / max(sample.size)
            sample = sample.resize(
                (
                    max(1, int(sample.width * scale)),
                    max(1, int(sample.height * scale)),
                )
            )
        colors = sample.getcolors(maxcolors=TEXT_LIKE_COLORS)
        if colors is None or len(colors) > TEXT_LIKE_COLORS:
            return False
        edges = sample.convert("L").filter(ImageFilter.FIND_EDGES)
        width, height = edges.size
        if width > 4 and height > 4:
            edges = edges.crop((2, 2, width - 2, height - 2))
        histogram = edges.histogram()
        pixels = edges.width * edges.height
        strong = sum(histogram[64:]) / pixels if pixels else 0.0
    except Exception:
        return False
    return strong >= TEXT_LIKE_EDGE_RATIO


def _encode_modes(
    text_like: bool, image_format: str, jpeg_quality: int, webp_quality: int
):
    if text_like:
        yield "png", None
        yield "webp-lossless", None
    base = "webp" if image_format == "webp" else "jpeg"
    ceiling = webp_quality if base == "webp" else jpeg_quality
    quality = ceiling
    while quality >= 55:
        yield base, quality
        quality -= 10
    yield ("jpeg" if base == "webp" else "webp"), 60


def _encode(image: Any, buffer: Any, mode: str, quality: int | None) -> tuple[str, bool]:
    if mode == "png":
        image.save(buffer, format="PNG", optimize=True, compress_level=6)
        return "image/png", True
    if mode == "webp-lossless":
        image.save(buffer, format="WEBP", lossless=True, quality=100, method=4)
        return "image/webp", True
    if mode == "webp":
        image.save(buffer, format="WEBP", quality=quality, method=4)
        return "image/webp", False
    image.save(
        buffer, format="JPEG", quality=quality, optimize=True, progressive=True
    )
    return "image/jpeg", False


_CODEC_LOCK = threading.Lock()
_codecs_registered = False


def _register_optional_codecs() -> None:
    """按需注册 HEIC/AVIF 解码器；缺失时保持静默，由报错信息给出提示。"""

    global _codecs_registered
    if _codecs_registered:
        return
    with _CODEC_LOCK:
        if _codecs_registered:
            return
        try:
            import pillow_heif  # type: ignore[import-not-found]

            pillow_heif.register_heif_opener()
        except ImportError:
            pass
        try:
            import pillow_avif  # type: ignore[import-not-found]  # noqa: F401
        except ImportError:
            pass
        _codecs_registered = True


def _sniff_heif_family(data: bytes) -> str | None:
    """按 ISO-BMFF 的 ftyp box 判断 HEIC/AVIF，用于给出可行动的报错。"""

    if len(data) < 12 or data[4:8] != b"ftyp":
        return None
    brands = {data[8:12]}
    brands.update(
        data[offset : offset + 4] for offset in range(16, min(len(data), 64), 4)
    )
    if brands & {b"avif", b"avis"}:
        return "AVIF"
    if brands & {b"heic", b"heix", b"hevc", b"hevx", b"heim", b"heis", b"mif1", b"msf1"}:
        return "HEIC"
    return None


def unsupported_format_message(data: bytes) -> str:
    family = _sniff_heif_family(data)
    if family == "HEIC":
        return (
            "HEIC/HEIF image is not supported in this runtime; "
            "install pillow-heif to enable it"
        )
    if family == "AVIF":
        return (
            "AVIF image is not supported in this runtime; "
            "upgrade Pillow (>= 11.2) or install pillow-avif-plugin"
        )
    return "file is not a supported image"