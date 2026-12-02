# HSP-WiZ

WiZ-Plugin für HomeSphere. Es steuert WiZ-Lampen und -Steckdosen über die lokale UDP-API (Port 38899), ganz ohne Cloud und ohne
Zugangsdaten. Plugin-ID: `wiz`.

## Was es kann

| Gerät | Funktion | Art |
|---|---|---|
| Lampe | **Licht**: an/aus, Helligkeit, Farbtemperatur (im Bereich der Lampe), Farbe (nur RGB-Lampen) | Licht |
| Lampe | **Szene** (Ozean, Kamin, Fokus, …) | Auswahl; die Namen folgen der Systemsprache (de/en), gespeichert wird die sceneId |
| Steckdose | **Schalter** an/aus | Schalter (Steckdose) |
| Steckdose | **Leistung** in W | Sensor, nur wenn die Steckdose sie meldet |
| beide | **WLAN-Signal** (dBm) | Sensor, Diagnose (standardmäßig deaktiviert) |

Die Geräte-ID wird aus der MAC-Adresse gebildet (`wiz-<mac>`), die MAC steht auch als Kennung am Gerät. Nach jedem Befehl liest das
Plugin den Zustand sofort zurück. Antwortet ein Gerät nicht, sind seine Funktionen „nicht erreichbar“ (ein Warn-Eintrag je Wechsel).

## Hinzufügen

In HomeSphere unter **Verwaltung → Geräte & Dienste → Integrationen → Gerät hinzufügen → „WiZ-Lampen und -Steckdosen hinzufügen“**:
Die Suche startet sofort (**Lampen im Netz suchen**). Je gefundenem Gerät gibt es **Hinzufügen**, dazu **Alle hinzufügen**. Namen
werden aus Art und den letzten MAC-Bytes gebildet und lassen sich in HomeSphere umbenennen. Unter „Weitere Angaben (optional)“ kann
man ein Gerät, das die Suche nicht findet, mit seiner IP-Adresse hinzufügen. Die Übersichtsseite listet die Geräte (nach Name sortiert) und
bietet **Entfernen**. Die Geräteliste liegt in `devices.json` im Datenverzeichnis des Plugins (Modus 0600, keine Geheimnisse).

Voraussetzung: Die Geräte sind in der WiZ-App eingerichtet. In der App kann es nötig sein, unter *Einstellungen → Lokale Kommunikation*
die lokale Steuerung zu erlauben.

**IP-Wechsel:** Antwortet ein Gerät dreimal in Folge nicht, sucht das Plugin (höchstens alle 2 Minuten) per Broadcast nach der MAC-Adresse
und übernimmt die neue IP. Auch jede Suche über „Gerät hinzufügen“ aktualisiert die Adressen bekannter Geräte.

## Konfiguration

`poll_seconds` (5–300, Standard 15): Abfrageintervall. Änderungen direkt an der Lampe erscheinen spätestens danach in HomeSphere.
Das Plugin nutzt Polling; die Push-Registrierung der WiZ-API (Sync-Meldungen) ist nicht umgesetzt.

## Docker

Die Suche arbeitet mit UDP-Broadcasts in die privaten Netze der Schnittstellen. HomeSphere braucht dafür das **Host-Netzwerk**
(`network_mode: host`); im Bridge-Netz findet die Suche nichts (das Hinzufügen per IP-Adresse geht, sofern sie erreichbar ist).
Gesucht wird nur in den privaten IPv4-Netzen des Hosts (höchstens 8, zeitlich begrenzt); Geräte außerhalb privater Adressbereiche
werden abgelehnt.

## Installation

In HomeSphere unter **Verwaltung → Erweiterungen → Plugins → Von GitHub installieren** die Repo-URL
`https://github.com/Code-Sphere-Development/HSP-WiZ` eintragen (Pakete: linux/amd64, linux/arm64, darwin/arm64; nicht signiert, nur aus diesem Repo installieren).

## Geprüft und angenommen

Alle Tests laufen gegen Loopback-Fakes (UDP-Server, die die WiZ-API nachbilden); **echte WiZ-Geräte waren nicht beteiligt.**
Das Protokoll ist aus der öffentlichen Community-Dokumentation übernommen und daher **ungeprüft** in diesen Punkten:

- Antwortformat von `getPilot`, `getSystemConfig`, `getModelConfig` (Farbtemperatur-Bereich aus `cctRange`, sonst 2200–6500 K) und `setPilot`.
- `getPower` liefert `pc` in Milliwatt (Steckdosen mit Messung); ohne Antwort gibt es keine Leistungsfunktion.
- Lampenart (RGB / weiß einstellbar / nur dimmbar / Steckdose) aus dem Modulnamen, sonst aus den gemeldeten Feldern; die Szenenlisten für
  weiße Lampen und reine Dimmer sind geschätzt. Lehnt eine Lampe eine Szene ab, erscheint ein Fehler.
- Die kleinste Helligkeit der Lampen ist 10 %; kleinere Werte werden auf 10 angehoben, 0 schaltet aus.
- Szene „Rhythmus“ (1000) und „Keine“ (0) werden nur angezeigt, nicht angeboten.
- Lüfter-Module (FANDIM) werden wie Lampen behandelt (Lüfterfunktion fehlt).

## Entwicklung

`make build`, `make test`, `make check SMARTHOME=<pfad>/smarthome`, `make package`. Das SDK kommt über `go.work` (lokal) bzw. den
ausgecheckten HomeSphere-Stand (Release-Workflow, fest auf `v0.8.2`).
