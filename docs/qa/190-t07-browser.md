# QA 190 — T07 tool browser chạy Chromium trong image

> Ngày: 2026-12-07 ICT. Kiểm trên VPS 2 với image `goso-full-gateway:browser-test` (nhánh `feat/190-browser-sidecar`).

## Thay đổi

- `Dockerfile`: build arg `WITH_BROWSER=0|1`. Khi bằng 1, cài `chromium` + `font-noto` (Alpine),
  `GOSO_BROWSER_BIN=/usr/bin/chromium`, `HOME=/tmp`.
- `compose.yml`: truyền `GOSO_WITH_BROWSER` vào build arg.
- Image mặc định không đổi kích thước; image browser ~1,38 GB (so ~294 MB).

## Bằng chứng

```text
$ docker build --build-arg GIT_COMMIT=66ba4ef -t goso-full-gateway:browser-test .
size=1382447932  (~1,38 GB)

$ docker run --rm --memory=768m --entrypoint /usr/bin/chromium goso-full-gateway:browser-test \
    --headless --disable-gpu --no-sandbox --dump-dom https://example.com
<!DOCTYPE html><html lang="en"><head><meta charset="utf-8">...<title>Example Domain</title>...
exit=0
```

Cảnh báo `dbus` xuất hiện nhưng Chromium vẫn render và trả DOM.

## Vận hành

- Build prod: `--build-arg WITH_BROWSER=1`; compose đọc `GOSO_WITH_BROWSER=1`.
- Nâng `mem_limit` gateway lên ≥ 1,5 GB trước khi bật browser (hiện 512 MB).
- Rollback: deploy lại image cũ; không có migration dữ liệu.

## Giới hạn

- Đây là Chromium headless chụp/đọc trang, không phải phiên Playwright/pinchtab có state.
- Chưa bật trên prod trong đợt này để tránh tăng RAM đột ngột; image đã kiểm sẵn sàng.

## Deploy prod (2026-12-07 15:00 ICT)

Image `goso-full-gateway:602ec24-browser` (build `--build-arg WITH_BROWSER=1`),
`mem_limit` nâng 512 MB → **1.5 GB** qua compose override. Replica B giữ image lean `602ec24`.

```text
$ docker ps --filter name=goso-full-gateway
goso-full-gateway    goso-full-gateway:602ec24-browser  Up (healthy)
$ docker exec goso-full-gateway /usr/bin/chromium --version
Chromium 136.0.7103.113 Alpine Linux
$ docker exec goso-full-gateway /usr/bin/chromium --headless --disable-gpu --no-sandbox --dump-dom https://example.com
<title>Example Domain</title>   exit=0
$ docker stats --no-stream goso-full-gateway
mem=293.6MiB / 1.5GiB
```

Tool `browser` vẫn qua approval như thiết kế; runtime đã có binary và đủ RAM để chạy.
