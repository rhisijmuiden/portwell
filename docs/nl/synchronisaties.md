# Synchronisaties

Portwell houdt twee mappen op verschillende systemen gelijk: een NAS en een
Windows-bestandsserver, of een FTP-server ergens op internet en een map van
jou. Ga naar **Bestanden > Synchronisaties** en kies **Nieuwe synchronisatie**.
Een wizard vraagt om de twee mappen, de richting, de regels en de planning. In
de laatste stap bekijk je een voorbeeld van alles wat de eerste keer zou
gebeuren, voordat er iets gekopieerd of verwijderd wordt.

## Voorbeeld: UNAS Pro 8 en een Windows-bestandsserver

1. Koppel beide bij **Opslag** als SMB-share, elk met een account dat mag lezen
   en schrijven.
2. Kies bij de wizard de UNAS als kant A en de bestandsserver als kant B.
3. Kies **Tweeweg**. Zet bij **Verwijderingen overnemen** een kant uit als die
   kant alles moet bewaren, als een soort back-up.
4. Bekijk het voorbeeld en activeer de job.

## Richtingen

- **Tweeweg**: nieuwe en gewijzigde bestanden gaan twee kanten op. Per kant
  kies je of verwijderingen worden overgenomen.
- **Back-up**: alles gaat van A naar B. Op B wordt nooit iets verwijderd.
- **Spiegel**: B wordt een exacte kopie van A. Wat alleen op B staat, verdwijnt.

## Vangnet

- Verwijderde en vervangen bestanden gaan naar de prullenbak en de
  versiegeschiedenis. Op een zelf ingevulde FTP-server komen ze 30 dagen in
  `.portwell/trash`.
- Zou een uitvoering meer dan 25% van de bestanden verwijderen of vervangen, of
  is een kant ineens leeg? Dan gebeurt er niets totdat jij akkoord geeft.
- Een synchronisatie vervangt geen [back-up](../backups.md): een fout die
  niemand ziet, gaat gewoon mee naar de andere kant.

## Als er iets misgaat

Een job die mislukt wordt niet uitgezet. Portwell probeert het eerst opnieuw
(standaard 3 keer, met 5 minuten ertussen) en mailt pas als dat niet helpt.
Daarna blijft de job volgens zijn planning lopen.

## Synchronisaties van medewerkers

Bij **Synchronisaties > Toegang** kies je wie zelf jobs mag maken: niemand,
gekozen groepen en gebruikers, of iedereen.

- Een job kan nooit meer dan de eigenaar zelf. De rechten op de map worden bij
  elke uitvoering opnieuw gecontroleerd, en ook tijdens een lange uitvoering.
- Gaat het account uit, wordt het verwijderd of vervalt het recht op
  synchronisaties? Dan gaan alle jobs van die persoon meteen **op hold**.
  Er wordt niets weggegooid. Beheerders krijgen een mail en kunnen de job
  **overnemen**: dan wordt het een job van de server, die blijft lopen.
- Jobs van beheerders horen bij de server en hangen niet aan een account.
- Gebruikers kunnen een eigen FTP-server invullen. Die moet op internet staan;
  het interne netwerk is zo niet te bereiken, tenzij jij een adres toestaat.
  Let op: andere delen van je netwerk met publieke IPv6-adressen, en je eigen
  publieke adres als Portwell in Docker of achter NAT draait, herkent Portwell
  niet als intern. Schermen die iets gevoeligs af, blokkeer ze dan in de
  firewall of zet eigen servers van gebruikers uit.
- Jobs van de server gaan voor. Een job van een medewerker die in de weg zit,
  stopt even en gaat daarna verder.

## Statusmail en rapporten

Met **Statusmail** kiest iedereen zelf voor een dagelijks of wekelijks
overzicht. Per job zie je de laatste uitvoeringen: wat er is binnengehaald,
vervangen, verwijderd of overgeslagen, en waarom. Exporteren kan als CSV.

Meer details staan in de [Engelse handleiding](../sync.md).
