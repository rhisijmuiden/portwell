# Portwell snelstart (Nederlands)

Portwell is een gratis open-source bestandsserver met FTP, FTPS, SFTP, SCP,
WebDAV en een moderne webinterface. Alle functies zitten erin, zonder
licenties of gebruikerslimieten.

## Installeren

- **Windows Server / Windows 10+:** download
  `portwell_<versie>_windows_amd64_setup.exe` van
  [Releases](https://github.com/rhisijmuiden/portwell/releases/latest) en voer
  het uit. Portwell draait daarna als de service *Portwell File Server*. Het
  installatieprogramma toont aan het eind je beheerderstoken.
  ([details](../install-windows.md))
- **Linux:** `.deb` of `.rpm` installeren, of
  `curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/portwell/main/packaging/linux/install.sh | sudo sh`.
  ([details](../install-linux.md))
- **Docker:** `docker compose up -d` met
  [docker-compose.yml](../../docker-compose.yml). ([details](../install-docker.md))

Open daarna `http://<server>:8080`, log in met het token en kies rechtsboven
**Nederlands**.

## Eerste stappen

1. **Opslag:** koppel een lokale map, SMB-share, NFS-export of FTP-server.
2. **Shares:** publiceer mappen en geef gebruikers of groepen rechten.
3. **Mailserver:** stel je SMTP-server en huisstijl in, en verstuur een
   testmail. ([details](../mail.md))
4. **Aanmelden & SSO:** koppel Microsoft 365, of maak lokale gebruikers aan
   en mail ze een uitnodiging. Wachtwoorden worden nooit gemaild: de
   gebruiker kiest zelf een wachtwoord via een eenmalige link.
5. **Back-ups:** maak een backuptaak naar een andere server (SFTP, SCP, FTPS,
   FTP of een map), met versleuteling, planning en bewaartermijn.
   Terugzetten kan vanuit **Back-ups > Terugzetten**, ook op een nieuwe
   server. ([details](../backups.md))
6. **Zoraxy:** zet Portwell achter Zoraxy voor HTTPS en stel `publicURL` en
   `trustedProxies` in. ([details](../reverse-proxy-zoraxy.md))

## NTFS-rechten (Windows)

Bestanden in een lokale map krijgen de rechten van de map waarin ze staan, ook
na verplaatsen of terugzetten. Vul bij **Gebruikers > bewerken** het
**Windows-account** in, dan staan uploads op naam van die gebruiker in plaats
van het serviceaccount. Bij Microsoft 365-gebruikers gaat dat vanzelf als het
e-mailadres ook de inlognaam in Active Directory is.
([details](../install-windows.md#ntfs-permissions))

## Synchronisaties

Houd een NAS, bestandsserver of FTP-server gelijk met een andere map, bij
**Bestanden > Synchronisaties**. Zie [synchronisaties.md](synchronisaties.md).

## Updates

Klik rechtsboven op **Info** voor de huidige versie, **Controleren op
updates** en **Installeren**. In hetzelfde venster wissel je tussen het
productiekanaal (branch `main`) en het testkanaal (branch `test`).
