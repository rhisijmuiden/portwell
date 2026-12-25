# Inlogbeveiliging

Het beheermenu **Toegang → Beveiliging** heeft vier tabbladen. Wijzigingen werken direct, je hoeft niet te herstarten.

## IP-toegang

- Met **IP-regels** sta je een adres (`203.0.113.7`) of netwerk (`10.0.0.0/8`, ook IPv6) toe of blokkeer je het. Dat kan voor alle protocollen of voor een selectie: webinterface, FTP/FTPS, SFTP/SCP en WebDAV. Een blokkeerregel wint altijd.
- **Alleen toegestane adressen**: voor de protocollen die je hier aanzet, kunnen alleen adressen verbinden die bij een toestaanregel passen.
- Portwell slaat geen regels op die het adres blokkeren waarmee je zelf de webinterface gebruikt.
- Draait Portwell achter Zoraxy? Zet de proxy dan in `http.trustedProxies`, zodat Portwell het echte adres van de client ziet. Zet voor FTP en SFTP het PROXY-protocol aan bij de protocolinstellingen.
- Ben je jezelf toch buitengesloten? Voer `portwell reset-ip-rules` uit op de server en herstart Portwell.

## Brute-force bescherming

Na *N* mislukte inlogpogingen voor één gebruikersnaam vanaf één adres binnen het tijdvenster wordt die combinatie geblokkeerd voor de ingestelde blokkeertijd. Na 3×N mislukte pogingen wordt het adres voor alle gebruikersnamen geblokkeerd. Je kiest zelf welke protocollen beschermd worden en welke adressen nooit geblokkeerd worden. In **Nu geblokkeerd** zie je de actieve blokkades en kun je ze opheffen. Elke blokkade komt in het activiteitenlog.

## Inloggen in twee stappen (TOTP)

Lokale accounts zetten dit aan onder **Mijn account** en krijgen daarbij 10 herstelcodes die elk één keer werken. Het beleid kan *optioneel*, *verplicht voor beheerders* of *verplicht voor iedereen* zijn. Als het verplicht is, stellen gebruikers het in bij de volgende keer dat ze inloggen. Uitgenodigde gebruikers doen dat direct nadat ze een wachtwoord hebben gekozen.

- Microsoft 365-accounts gebruiken de MFA van Microsoft en vallen hier niet onder.
- Die inlog werkt ook voor de webdisk, FTP en SFTP, zie [Microsoft 365](../microsoft-365.md#webdisk-ftp-and-sftp) (Engels).
- Staat inloggen in twee stappen aan, dan accepteren FTP, SFTP en WebDAV het accountwachtwoord niet meer. Alleen app-wachtwoorden en SSH-sleutels werken dan nog.
- Is een gebruiker zijn telefoon kwijt? Dan reset een beheerder het in het gebruikersvenster. Het admin-token (`portwell reset-token`) is de noodtoegang.

## Bandbreedte

- **Per protocol** (Beveiliging → Bandbreedte): de totale upload- en downloadsnelheid van alle verbindingen van dat protocol samen.
- **Per gebruiker** (gebruikersvenster): gedeeld door alle sessies van die gebruiker.
- **Per groep** (groepsvenster): geldt voor leden zonder eigen limiet. Zit een gebruiker in meerdere groepen met een limiet, dan geldt de ruimste.

Een overdracht krijgt de laagste van de gebruikerslimiet en de protocollimiet. Waarden zijn in KB/s, 0 betekent geen limiet.
