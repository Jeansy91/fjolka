# Your account

Here you change your name, picture and password, protect your sign-in and manage what is connected to your profile. Open your profile picture at the top right and choose **Settings**.

## Profile

Under **Settings › Profile**:

- **Upload picture** adds a profile picture. Drag it into place and zoom, then save. **Change picture** and **Remove** work later.
- **Display name** is the name shown in the app. Choose **Save**.
- Your username can't be changed.

The page also says whether you are a **Member** or an **Admin**.

## Password

1. Open **Settings › Security**.
2. Enter **Current password** and **New password** (at least 8 characters).
3. Choose **Save**.

After a change your other devices are signed out and all app passwords are revoked. Create new ones for your apps. Passkeys and two-factor sign-in stay.

Forgot your password? Ask your admin to set a new one, see [People and permissions](../admin/users.md).

## Two-factor sign-in

With two-factor sign-in, your password alone is no longer enough. You also type a six-digit code from an authenticator app on your phone, such as Aegis, 2FAS or Google Authenticator. It is optional.

1. Open **Settings › Security** and choose **Set up** under **Two-factor sign-in**.
2. Enter your password.
3. Scan the picture with your authenticator app. If that does not work, type the key shown below it into the app.
4. Enter the code the app shows.
5. Save the ten recovery codes, for example in a password manager. They are shown only once.

From then on, Fjolka asks for a code after your password. If you don't have your phone, choose **Use a recovery code**. Each one works once. **New recovery codes** replaces all of them, **Turn off** ends two-factor sign-in. Both need your password and a code.

Devices that are already signed in stay signed in. Apps with an app password keep working and never ask for a code.

A code is always rejected? The clock of your phone or the server is probably wrong. Turn on automatic time.

## Passkeys

With a passkey you sign in with your fingerprint, your face or the screen lock of your device, without password and code.

1. Open **Settings › Security** and choose **Add a passkey**.
2. Give it a name and enter your password, and a code if two-factor sign-in is on.
3. Confirm in the window of your browser or password manager.

The sign-in page then has a button **Sign in with a passkey**. You can have up to 20 passkeys, and rename or remove them.

- Passkeys need an address with a domain name and HTTPS. With an IP address or plain HTTP, browsers do not allow them. Your admin finds help under [Reverse proxy and HTTPS](../admin/reverse-proxy.md#passkeys).
- A passkey belongs to the address you added it at. If your server gets a new name or port, add a new one.
- Your password stays valid. To protect your account against a leaked password, turn on two-factor sign-in too.
- The Android app does not support passkeys. Sign in there with password and code.

Lost your device and your recovery codes? Ask your admin to reset both, see [People and permissions](../admin/users.md#two-factor-sign-in-and-passkeys).

## App passwords

Apps such as Symfonium connect with app passwords, one per app or device. Manage them under **Settings › Apps**: create, copy and **Revoke** them. You see when each was last used. You can have up to 20. Admins cannot see your app passwords. How to set up an app: [Subsonic apps](apps.md#subsonic-apps).

## Other settings

| Where | What |
| --- | --- |
| **Settings › Appearance** | Colour theme, brightness, language, lossless tags. See [Getting started](getting-started.md#language-and-look). |
| **Settings › Playback** | [Sound quality](playback.md#sound-quality), Chromecast, playlist suggestions, disliked songs, automatic loading of new music. |
| **Settings › Apps** | The Android app and app passwords. |
| **Settings › Spotify** | Connect Spotify for [imports](playlists.md#import-from-spotify). |

Some settings belong to the device you use, such as **Streaming quality** and the Google Cast switch.

## Sign out

Open your profile picture and choose **Sign out**. Do this on shared computers. In the Android app your downloads stay on the phone and only you see them again after signing in.

## What others see

Others see your shared playlists with your name. Your history, likes and settings are yours. If you play on a Chromecast, others see that device as **In use**.

## Leaving

Only an admin can remove an account. Removing it deletes your plays and likes. Ask your admin.
