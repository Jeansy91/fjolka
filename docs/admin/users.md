# People and permissions

Everyone in your house gets an account. All share one library, and each has their own plays, likes, playlists and mixes. This page shows how to manage accounts and what each role may do.

![Administration, People](../screenshots/admin-people.png)

## Roles

There are two roles.

| You can | Member | Admin |
|---------|--------|-------|
| Listen, search, make playlists, like and dislike | yes | yes |
| Use the Subsonic API with own app passwords | yes | yes |
| Request music | yes, with your rules for approval and limit | yes, accepted at once, no limit |
| Approve or reject requests | no | yes |
| Open **Administration** (library, covers, tidy up, downloads, people) | no | yes |
| Change covers of albums, add Chromecasts by IP address | no | yes |

The server always keeps at least one admin.

## Add a person

1. Open **Administration › People**.
2. Press **Add person**.
3. Fill in **Username**, **Display name** (optional), **Password** and **Role**.
4. Press **Add person** again.

A username has 1 to 64 characters: letters, digits, `.`, `_`, `-` and `@`. Upper and lower case do not matter when signing in. It cannot be changed later. A password needs at least 8 characters.

Give the person the address and the first password. They can change it under **Settings › Security**.

## Change a role

Open the menu next to the name and choose **Make admin** or **Make member**.

## Passwords

- Each person changes their own password under **Settings › Security**. Other devices are then signed out.
- An admin sets a new password for someone else with **Set password** in the menu. The person is signed out everywhere.
- In both cases all app passwords of that account are revoked. Mobile apps need a new one.

If nobody can sign in as admin any more, see [Troubleshooting](troubleshooting.md#the-admin-password-is-forgotten).

After 10 failed attempts from one address for one name within 15 minutes, signing in is blocked for a while. There are also limits of 30 per address and 50 per username.

## Two-factor sign-in and passkeys

Everyone decides for themselves whether to use them, under **Settings › Security**, see [Your account](../user/account.md#two-factor-sign-in). You see in the list who does. Both stay when a password changes: if someone else may have had access to an account, reset them too.

If someone lost their phone and their recovery codes, open the menu next to the name and choose **Reset 2FA and passkeys**. Fjolka removes the second factor, the recovery codes and all passkeys of that person and signs them out everywhere. The password stays. You cannot do this for yourself. If you are the only admin, use the [command on the server](troubleshooting.md#the-second-factor-is-lost).

App passwords work without a second factor, because Subsonic apps cannot ask for one. They only open the Subsonic API, not the web app.

## App passwords

Subsonic apps do not get the account password. Each person creates one app password per app under **Settings › Apps** with **Create app password**, and revokes it with **Revoke**. It is shown once. Admins cannot see the app passwords of others. See [subsonic.md](../subsonic.md).

## Remove a person

Choose **Remove** in the menu next to the name and confirm. Their plays, likes and playlists are deleted. This cannot be undone. The music stays. You cannot remove yourself.

## Profile pictures

Each person sets their own picture under **Settings › Profile** with **Upload picture**, and removes it with **Remove**. The picture is stored in the database. Admins cannot set pictures for others.

## Request rules per person

Under each member in **Administration › People** you find two settings:

- **Wishes need approval**: default, **Yes** or **No**.
- **Weekly limit**: default, **Unlimited** or a number per week.

The defaults for everyone are under **Administration › Requests**. See [Requests and new releases](requests.md).
