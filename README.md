# Skini

Save a video or its sound from YouTube, TikTok, Instagram or Facebook. **[Open the setup page](https://stefi421.github.io/skini/)**

- **Windows:** one file, nothing to install.
- **iPhone:** runs on the phone itself inside the free app a-Shell mini.
- **Android:** the page points to YTDLnis, a separate open-source app.

Only download your own videos and ones you have permission for.

## Build

- Windows: `cd src/windows && GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o ../../docs/Skini.exe .`
- iPhone: `cd src/iphone && python3 build.py`

Skini uses [yt-dlp](https://github.com/yt-dlp/yt-dlp), [FFmpeg](https://ffmpeg.org) and, on Windows, [Deno](https://deno.com). It downloads yt-dlp on first use and checks its SHA-256.
