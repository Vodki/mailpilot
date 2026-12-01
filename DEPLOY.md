# Déployer mailpilot sur un VPS

Guide pas à pas, écrit pour être suivi tel quel (par une personne ou par un
agent). Il décrit l'installation qui a été validée sur la vraie boîte de
Louis : OVH Email Pro (`pro3.mail.ovh.net`), interface web, sans Telegram ni
Todoist, LLM `claude -p` avec le jeton d'abonnement Claude. Le README
détaille chaque fonction ; ce fichier ne garde que ce qu'il faut pour
installer.

## 0. À savoir avant de commencer

- **Une seule instance par boîte mail.** mailpilot tourne peut-être encore
  sur le Mac de Louis (`pkill -f 'bin/mailpilot run'` sur le Mac pour
  l'arrêter). Arrête-le dès que le VPS fonctionne, sinon les deux résument et
  agissent sur la même boîte.
- **Aucun secret dans le dépôt.** `.env` et `config/` restent sur le VPS
  (tous deux dans `.gitignore`). Ne les commite jamais, ne les affiche pas
  dans des logs.
- **Ce que seul Louis peut fournir** : le mot de passe de sa boîte OVH, le mot
  de passe qu'il veut pour l'interface web, et le jeton Claude (il se crée
  en se connectant à son compte Claude dans un navigateur). Demande-les-lui
  ou fais-les-lui saisir lui-même ; ne les invente pas.
- **Code à déployer** : `main` (phases 0 à 8, correctifs de l'essai réel,
  notifications web).
- **Notifications sur iPhone** : elles passent par le Web Push de la PWA
  (pas d'app native, pas de compte Apple Developer, pas de Telegram). Il faut
  que Louis ouvre l'interface en **HTTPS** : voir l'étape 7 et la section
  « Notifications sur iPhone ».

## 1. Prérequis du VPS

- Linux x86_64 ou arm64, 1 vCPU et 1 Go de RAM suffisent.
- Docker avec le plugin compose (`docker compose version`).
- git.
- Réseau sortant : `pro3.mail.ovh.net` ports 993 (IMAP) et 587 (SMTP),
  `api.anthropic.com` et `claude.ai` en HTTPS (le LLM, et le téléchargement de
  Claude Code au build), `proxy.golang.org` au build, et pour les
  notifications les services push en HTTPS : `web.push.apple.com` (iPhone,
  Safari), `fcm.googleapis.com` (Chrome, Android),
  `updates.push.services.mozilla.com` (Firefox).
- Aucun port entrant à ouvrir à part SSH : l'interface web reste sur le
  loopback du VPS (étape 7 pour y accéder).

## 2. Récupérer le code

```sh
git clone https://github.com/Vodki/mailpilot.git
cd mailpilot
git checkout main
```

## 3. Configuration : `config/config.yaml`

```sh
cp -r config.example config
```

Puis modifie `config/config.yaml`. Les chemins `/config` et `/data` sont ceux
du conteneur : ne les change pas avec Docker. Valeurs à mettre (le reste du
fichier d'exemple convient) :

```yaml
imap:
  host: pro3.mail.ovh.net
  port: 993
  security: tls
  username: <adresse complète de Louis>     # à demander à Louis
  # OVH n'annonce pas SPECIAL-USE : ces noms sont obligatoires.
  drafts_folder: "Brouillons"
  sent_folder: "Éléments envoyés"
  trash_folder: "Éléments supprimés"
  archive_folder: ""   # pas de dossier Archive chez OVH : « Archiver » échoue tant qu'il n'existe pas
  bootstrap_days: 7
  triage_silent: true  # résume aussi les mails importés au premier démarrage

smtp:
  host: pro3.mail.ovh.net
  port: 587
  security: starttls
  send_enabled: true   # Louis a demandé l'envoi le 2026-12-01 ; chaque envoi reste à double confirmation
  from_name: ""        # nom affiché, à demander à Louis s'il en veut un

telegram:
  chat_id: 0           # 0 + jeton vide = mode web seul

todoist:
  enabled: false

web:
  enabled: true
  listen: 0.0.0.0:8484   # avec Docker : écoute dans le conteneur…
  allow_remote: true     # …et n'est publié que sur le loopback de l'hôte (étape 6)
  public_url: ""         # l'adresse https://… de l'étape 7 (obligatoire pour les notifications iPhone)
  push:
    enabled: true        # notifications web des mails importants (défaut)
```

Les noms des dossiers OVH dépendent de la langue de la boîte. En cas de
doute, `check` (étape 5) liste les dossiers du serveur.

`config/profile.md` : le profil de Louis (rôle, projets, personnes clés, ton).
Il améliore le tri et les brouillons. Laisse l'exemple si Louis ne l'a pas
encore écrit. `config/rules.yaml` : mets `rules: []` si Louis n'a pas de
règles (le fichier d'exemple contient des règles fictives).

## 4. Secrets : `.env`

```sh
cp .env.example .env
chmod 600 .env
```

Variables attendues (valeurs entre apostrophes simples) :

| Variable | Obligatoire | Contenu |
| --- | --- | --- |
| `MAILPILOT_IMAP_PASSWORD` | oui | mot de passe de la boîte OVH (sert aussi au SMTP) |
| `MAILPILOT_WEB_PASSWORD_HASH` | oui (web) | hash argon2id, voir ci-dessous ; jamais le mot de passe en clair |
| `CLAUDE_CODE_OAUTH_TOKEN` | oui, ou la clé d'API | jeton `sk-ant-oat…` créé par `claude setup-token` |
| `ANTHROPIC_API_KEY` | non | à la place du jeton : facturation à l'usage, hors abonnement |
| `MAILPILOT_SMTP_PASSWORD` | non | seulement s'il diffère du mot de passe IMAP |
| `MAILPILOT_TELEGRAM_TOKEN` | non | laisser vide (mode web seul) |
| `MAILPILOT_TODOIST_TOKEN` | non | laisser vide |
| `MAILPILOT_VAPID_PRIVATE_KEY` | non | laisser vide : mailpilot crée la clé des notifications au premier démarrage et la garde dans sa base |

**Hash du mot de passe web** (Louis tape le mot de passe, 12 caractères
minimum ; seul le hash s'affiche) :

```sh
docker compose -f deploy/docker-compose.yml build
docker compose -f deploy/docker-compose.yml run --rm -T mailpilot web-password
```

Copie la ligne `$argon2id$…` dans `.env`, **entre apostrophes simples** :
`MAILPILOT_WEB_PASSWORD_HASH='$argon2id$v=19$…'`. Sans elles, Docker
Compose interprète les `$`.

**Jeton Claude** : Louis le crée sur une machine qui a un navigateur, avec
`claude setup-token` (Claude Code, ou le binaire fourni avec l'app Claude), et
colle le jeton affiché dans `CLAUDE_CODE_OAUTH_TOKEN`. Il vaut environ un an.
Avec ce jeton, mailpilot lance `claude -p` sans `--bare` (qui n'accepte
qu'une clé d'API), dans un dossier et un HOME temporaires vides : aucun
outil, aucun fichier, aucune mémoire n'est exposé au modèle.

## 5. Vérifier avant de lancer

```sh
docker compose -f deploy/docker-compose.yml run --rm mailpilot check -skip telegram,todoist
```

Attendu : `[OK]` pour `store`, `imap` (IDLE, dossiers trouvés), `smtp`
(« authentification réussie (AUTH LOGIN) », aucun message envoyé) et `llm`
(« aucun outil ni MCP exposé »). `check` ne modifie rien : la boîte est ouverte
en lecture seule et aucun mail n'est envoyé.

Erreurs rencontrées pendant l'essai réel et leur cause :

| Message | Cause | Correction |
| --- | --- | --- |
| `server does not offer AUTH PLAIN` | version antérieure à la PR #11 | déployer la PR #11 (repli AUTH LOGIN) |
| LLM `Not logged in` | version antérieure à la PR #11 (`--bare`), ou jeton vide | PR #11, et vérifier `CLAUDE_CODE_OAUTH_TOKEN` |
| brouillons refusés, pas de SPECIAL-USE | dossiers non renseignés | `drafts_folder`, `sent_folder`, `trash_folder` (étape 3) |
| `telegram.chat_id and MAILPILOT_TELEGRAM_TOKEN are required` | `web.enabled` n'est pas `true` | activer le web, ou configurer Telegram |
| `web.listen … is not a loopback address` | `allow_remote` manquant | `web.allow_remote: true` (Docker) |

## 6. Lancer en service

Dans `deploy/docker-compose.yml`, décommente la ligne `ports` pour publier
l'interface sur le loopback du VPS seulement :

```yaml
    ports: ["127.0.0.1:8484:8484"]
```

Puis :

```sh
docker compose -f deploy/docker-compose.yml up -d
docker compose -f deploy/docker-compose.yml logs -f
```

Attendu dans le log : `starting … "send_enabled":true`, un avertissement
`telegram not configured: running with the web interface only` (normal), la
connexion IMAP en IDLE, `bootstrap import` puis `summarizing…` ou les
analyses des mails des 7 derniers jours (environ 0,02 $ par mail). Aucune
ligne `level=ERROR`.

Le conteneur redémarre tout seul (`restart: unless-stopped`), y compris
après un redémarrage du VPS si le service Docker est activé
(`systemctl enable docker`).

## 7. Accéder à l'interface web

L'interface écoute sur `127.0.0.1:8484` du VPS. Au choix :

- **Tunnel SSH** depuis l'ordinateur de Louis :
  `ssh -N -L 8484:127.0.0.1:8484 <utilisateur>@<vps>`, puis
  http://localhost:8484.
- **Tailscale** (le plus simple sur téléphone) : installer Tailscale sur le
  VPS et sur ses appareils, puis `tailscale serve --bg 8484` sur le VPS pour
  servir l'interface en HTTPS sur le réseau privé. Mettre alors l'URL donnée
  par Tailscale dans `web.public_url` et redémarrer.
- **Proxy HTTPS public** (Caddy, nginx) : possible, mais l'interface donne
  accès à toute la boîte avec un seul mot de passe. Préférer les deux
  options précédentes. Si tu le fais : HTTPS obligatoire, `web.public_url`
  renseigné.

Connexion avec le mot de passe web choisi par Louis. Sur téléphone,
« Ajouter à l'écran d'accueil » installe l'application.

**Pour les notifications iPhone, l'interface doit être servie en HTTPS**
avec un certificat valide (exigence d'Apple pour le Web Push). Le tunnel SSH
(http://localhost) convient à un ordinateur, pas à l'iPhone. Avec
Tailscale, `tailscale serve` fournit ce HTTPS tout seul (adresse
`https://<machine>.<tailnet>.ts.net`, à activer une fois : HTTPS
certificates dans la console Tailscale, onglet DNS). Avec un proxy public,
Caddy obtient le certificat tout seul :

```
mail.exemple.fr {
    reverse_proxy 127.0.0.1:8484
}
```

Dans les deux cas, mettre cette adresse `https://…` dans `web.public_url`,
puis redémarrer le conteneur.

## 7 bis. Notifications sur iPhone

Rien à configurer côté serveur : la clé VAPID (qui signe les notifications)
est créée au premier démarrage et rangée dans la base (`/data`). Elle
survit aux mises à jour tant que le volume est conservé ; si la base est
perdue, il suffit de réactiver les notifications sur l'iPhone.

Ce que Louis fait sur son iPhone (iOS 16.4 ou plus récent) :

1. Ouvrir l'adresse `https://…` de l'étape 7 dans **Safari** (avec
   Tailscale : l'app Tailscale connectée).
2. Partager › **Sur l'écran d'accueil**, puis ouvrir mailpilot **depuis
   cette icône** (dans Safari, iOS ne propose pas les notifications web).
3. Se connecter, toucher la cloche en haut, **Activer les notifications**,
   puis **Autoriser**.
4. **Envoyer un test** : une notification doit arriver en quelques secondes.

Ensuite, chaque mail que l'IA classe urgent ou important (ceux qui allaient
sur Telegram) arrive en notification : priorité et expéditeur en titre,
objet et résumé en texte. Toucher la notification ouvre le mail. Les
newsletters, mails normaux et spams n'envoient rien. Le contenu est chiffré
de bout en bout jusqu'à l'iPhone : Apple ne le lit pas.

Bon à savoir :

- Les notifications arrivent même si Tailscale est coupé sur l'iPhone
  (elles passent par Apple) ; il faut Tailscale pour ouvrir le mail ensuite.
- Le log montre `web push sent … devices=1` à chaque envoi, et
  `push subscription removed` si l'iPhone s'est désabonné (app supprimée de
  l'écran d'accueil, autorisation retirée).
- Sur Mac ou PC, la même cloche fonctionne dans Safari, Chrome ou Firefox,
  y compris en local sur http://127.0.0.1:8484.
- Rien n'arrive : vérifier la cloche (« Notifications activées »), les
  Réglages iOS › Notifications › mailpilot, le mode Concentration, et que le
  VPS joint `web.push.apple.com` en HTTPS.

## 8. Exploitation

- **Mise à jour** : `git pull`, puis
  `docker compose -f deploy/docker-compose.yml up -d --build`. Les
  migrations de la base s'appliquent au démarrage.
- **Sauvegarde** : le volume `mailpilot-data` contient toute la base
  (`/data/mailpilot.db`). Les mails eux-mêmes restent sur le serveur OVH.
- **Couper l'envoi** : `smtp.send_enabled: false`, puis
  `docker compose -f deploy/docker-compose.yml restart`.
- **Recharger profil et règles** sans redémarrer :
  `docker compose -f deploy/docker-compose.yml kill -s SIGHUP mailpilot`.
- **Arrêter** : `docker compose -f deploy/docker-compose.yml down` (la base
  est conservée dans le volume).
- **Coût LLM** : chaque appel est enregistré dans la table `llm_calls` de la
  base (`cost_usd_micros`), sans Telegram il n'est pas affiché ailleurs.
  Compter environ 0,02 $ par mail trié. Les modèles et plafonds par appel
  sont dans `llm.tasks` de `config.yaml`.

## 9. Garde-fous en place

- Aucun envoi sans double confirmation dans l'interface (récapitulatif des
  destinataires, de l'objet et du texte, puis second clic), 10 envois par
  heure au plus (`smtp.max_sends_per_hour`).
- Les destinataires d'une réponse viennent des en-têtes, jamais du texte de
  l'IA ; pour un nouveau message, Louis les tape lui-même.
- « Supprimer » déplace vers « Éléments supprimés » ; mailpilot n'efface
  jamais un mail définitivement.
- Le contenu des mails est toujours traité comme une donnée par le LLM ;
  un mail qui contient des instructions pour une IA est signalé, et l'IA ne
  rédige rien en réponse à un mail suspect.
