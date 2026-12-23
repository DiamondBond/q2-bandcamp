# Bandcamp for Q2 Pod

Browse records with the click wheel, play a mix of new releases, and find the album behind a track on Bandcamp Radio. An independent card app for the Shanling Q2 running [Q2 Pod](https://github.com/DiamondBond/q2-pod).

## Install

On Q2 Pod 2.0 or later, open **Library → App Store → Bandcamp**. For manual installation, extract [bandcamp.zip](https://github.com/DiamondBond/q2-bandcamp/releases/latest/download/bandcamp.zip) at the root of the microSD card. It creates one hidden folder, `.bandcamp`.

Open **Streaming → Bandcamp**. Connect to Wi-Fi for browsing and streaming. The app plays public previews and radio shows without signing in. Artists choose which songs are available. A track with no preview stays in the tracklist and is skipped during playback.

## Find something to play

- **Discover** opens the best sellers. Choose a genre or switch to new arrivals. **Play mix** queues one available preview per release on the current page. Use Next to skip. Open **⋯** on Now Playing to find the album and the artist.
- **Search** works from the wheel or by touch. The first matches come before separate Tracks, Albums and Artists searches. **Recent searches** keeps the last eight on the card.
- **Cover Flow** opens the illustrated results on this page. Turn the wheel and press Centre to open a record. Return goes back to the list.
- **Bandcamp Radio** lists recent episodes. **Browse shows** groups them by series. Start a show and open **⋯** on Now Playing to see the track at the current time, when the episode supplies a tracklist. Choose it to explore the release while the show continues.

On an album, press **Play album** or pick the track to start from. Use **Open on phone** to scan the QR code and visit the release on Bandcamp, where you can support the artist.

## Keep a record

Hold **Play/Pause** on an artist, release, track or show to add it to **Saved**. Hold again to remove it. On Now Playing, the heart saves the current track or radio episode. Saved keeps up to 500 bookmarks on this Q2, independently of any Bandcamp account. **Recently played** remembers 25 releases and shows.

## Play purchases offline

Extract purchased albums into a folder called `Bandcamp` at the root of the card. Put each album in its own folder. Both layouts below also give matching online albums an **On card** shortcut.

```text
Bandcamp/
  Artist - Album/
    01 - First song.flac
    02 - Second song.flac
  Another Artist/
    Another Album/
      01 - First song.mp3
```

Open **On card** on the Bandcamp menu and pick a song. Q2 Pod plays its folder in track order. This menu appears when the folder exists. The app never saves streamed previews as music files.

## Files and network

- Back up `.q2/apps/bandcamp/library.json` before uninstalling to keep your bookmarks, listening history and recent searches. If Q2 Pod hasn’t moved the app yet, look in `.bandcamp/` for `library.json`. App Store removal deletes the hidden app folder. Music under `Bandcamp/` stays on the card.
- Search terms and requests for music, artwork and shows go to Bandcamp and its media hosts over HTTPS. The app uses public endpoints which can change. If a page fails, check Wi-Fi and the date on the Q2, then press Retry.
- The firmware handles Now Playing, volume and the audio output. A relay on `127.0.0.1:18473` serves only the selected queue, handles range requests and refreshes expired preview links. Its queue metadata and artwork live in RAM.

## Build

Use Go 1.24 or later and Python 3. The Go module pins the QR encoder. The two PNG icons and the shortcut image in `card/` are rendered from `icon.svg`.

```sh
go test ./...
go vet ./...
./build.sh
```

The result is `dist/bandcamp.zip`, with a Linux MIPS little-endian, soft-float executable. Q2 Pod's [card app interface](https://github.com/DiamondBond/q2-pod/blob/main/docs/internals.md#card-apps) handles the menu, covers and playback queue.

## Licence

This implementation is licensed under [GPL-3.0-only](LICENSE). [NOTICES](NOTICES) includes the Go and go-qrcode licence notices. The TLS bundle supplements Q2 Pod's trust store with the public GlobalSign Root R46 certificate.

This project is independent of Bandcamp. The service, music and artwork belong to their respective owners.
