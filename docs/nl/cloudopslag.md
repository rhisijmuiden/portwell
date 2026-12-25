# Cloudopslag en SFTP-servers

Onder *Opslag → Opslag toevoegen* koppel je OneDrive, SharePoint, Amazon S3
(en vergelijkbare diensten), Azure Blob Storage, Google Drive, Dropbox,
WebDAV-servers zoals Nextcloud, en Linux-servers via SFTP. Portwell meldt
zich aan met één account per koppeling. Wie wat mag, regel je in Portwell:
maak een share van een map en geef gebruikers en groepen rechten, of wijs een
persoonlijke map toe. Gebruikers hebben geen account bij de cloud nodig.

| Opslag | Account voor Portwell |
| --- | --- |
| OneDrive / SharePoint / Teams | App-registratie in Entra ID met de Microsoft Graph-**toepassingsmachtiging** `Files.ReadWrite.All` (OneDrive) of `Sites.ReadWrite.All` (SharePoint) en beheerderstoestemming. De app van *Aanmelden & SSO* mag je hergebruiken. |
| Amazon S3 en vergelijkbaar | Een sleutel die in de bestaande bucket mag lezen, schrijven, tonen en verwijderen. |
| Azure Blob Storage | Naam van het opslagaccount, toegangssleutel en een bestaande container. |
| Google Drive | JSON-sleutel van een serviceaccount, met een gedeelde drive of een Workspace-gebruiker. Google Docs, Sheets en Slides worden niet getoond. |
| Dropbox | Een eigen app in de Dropbox App Console; je keurt die één keer goed. |
| WebDAV | Het WebDAV-adres en een app-wachtwoord. |
| Linux / NAS via SSH | Gebruikersnaam met wachtwoord of sleutel. Je bevestigt één keer de host key. Links die buiten de startmap uitkomen worden geweigerd. Servers met alleen SCP, zonder SFTP, werken niet. |

Bestanden komen eerst in `<dataDir>/cloud-cache` op de Portwell-server en
gaan daarna op de achtergrond naar de cloud. Bij *Opslag* zie je wat nog
onderweg is. Lukt het uploaden niet, dan blijft Portwell het proberen, ook na
een herstart. Zorg voor genoeg vrije ruimte op de dataschijf.

`Files.ReadWrite.All` geeft de app toegang tot elke OneDrive in je
organisatie. Portwell opent alleen de OneDrive die je invult; bewaar het
geheim dus goed, of gebruik een aparte app-registratie.
