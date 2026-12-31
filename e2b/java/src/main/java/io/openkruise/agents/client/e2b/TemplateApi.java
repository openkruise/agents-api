package io.openkruise.agents.client.e2b;

import com.google.gson.JsonElement;
import com.google.gson.JsonObject;
import com.google.gson.JsonParser;
import com.google.gson.reflect.TypeToken;
import io.openkruise.agents.client.e2b.api.TemplatesApi;
import io.openkruise.agents.client.e2b.api.invoker.ApiClient;
import io.openkruise.agents.client.e2b.api.invoker.ApiException;
import io.openkruise.agents.client.e2b.api.invoker.JSON;
import io.openkruise.agents.client.e2b.api.invoker.Pair;
import okhttp3.Request;
import okhttp3.Response;

import java.io.IOException;
import java.lang.reflect.Type;
import java.util.Collections;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/**
 * Manages templates: list, get and delete.
 * The three operations are the ones Kruise Agents routes; snapshots are deleted
 * through the same endpoint as templates.
 */
public class TemplateApi {

    private static final Type TEMPLATE_LIST_TYPE = new TypeToken<List<TemplateInfo>>() {
    }.getType();

    // Same authentications as the generated template calls.
    private static final String[] TEMPLATE_READ_AUTH = {
        "AccessTokenAuth", "AuthProviderBearerAuth", "Supabase1TokenAuth",
        "ApiKeyAuth", "Supabase2TeamAuth", "AuthProviderTeamAuth"
    };

    private final ConnectionConfig config;
    private volatile TemplatesApi lowLevelApi;

    public TemplateApi(ConnectionConfig config) {
        this.config = config;
    }

    /**
     * Lists the templates of the team.
     * Kruise Agents returns every template in a single response, so the result is not paginated.
     */
    public List<TemplateInfo> list() throws ApiException {
        List<TemplateInfo> templates = JSON.deserialize(read("/templates"), TEMPLATE_LIST_TYPE);
        return templates != null ? templates : Collections.<TemplateInfo>emptyList();
    }

    /**
     * Retrieves a template together with its builds.
     *
     * @throws ApiException with code 404 when the template does not exist
     */
    public TemplateDetail getInfo(String templateID) throws ApiException {
        String body;
        try {
            body = read("/templates/" + config.getOrCreateApiClient().escapeString(templateID));
        } catch (ApiException e) {
            if (e.getCode() == 404) {
                throw new ApiException(404, "template " + templateID + " not found",
                    e.getResponseHeaders(), e.getResponseBody());
            }
            throw e;
        }
        return JSON.deserialize(body, TemplateDetail.class);
    }

    /**
     * Deletes a template or a snapshot.
     *
     * @return true if the template was deleted, false if it was not found
     */
    public boolean delete(String templateID) throws ApiException {
        try {
            lowLevelApi().templatesTemplateIDDeleteWithHttpInfo(templateID);
            return true;
        } catch (ApiException e) {
            if (e.getCode() == 404) {
                return false;
            }
            throw e;
        }
    }

    private TemplatesApi lowLevelApi() {
        if (lowLevelApi == null) {
            synchronized (this) {
                if (lowLevelApi == null) {
                    lowLevelApi = new TemplatesApi(config.getOrCreateApiClient());
                }
            }
        }
        return lowLevelApi;
    }

    /**
     * Fetches a template resource and returns its JSON body.
     *
     * The template reads bypass the generated client on purpose: it declares the
     * build status as a closed enum and the build ID as a UUID, while the server
     * can report a status outside of the enum (Kruise Agents reports "deleting"
     * for a template being deleted) and a build ID that is not a UUID. Either
     * would fail the decoding of the whole response.
     */
    private String read(String resource) throws ApiException {
        ApiClient apiClient = config.getOrCreateApiClient();
        Map<String, String> headers = new HashMap<String, String>();
        headers.put("Accept", "application/json");
        Request request = apiClient.buildRequest(null, resource, "GET",
            Collections.<Pair>emptyList(), Collections.<Pair>emptyList(), null, headers,
            Collections.<String, String>emptyMap(), Collections.<String, Object>emptyMap(),
            TEMPLATE_READ_AUTH, null);

        Response response = null;
        try {
            response = apiClient.getHttpClient().newCall(request).execute();
            String body = response.body() != null ? response.body().string() : null;
            if (!response.isSuccessful()) {
                throw statusError(response.code(), body, response.headers().toMultimap());
            }
            return body;
        } catch (IOException e) {
            throw new ApiException(e);
        } finally {
            if (response != null) {
                response.close();
            }
        }
    }

    /**
     * Builds the error of a non-2xx management API response. The message prefers
     * the {@code message} of the JSON error body over the bare status code.
     */
    private static ApiException statusError(int code, String body, Map<String, List<String>> headers) {
        String message = null;
        if (body != null && !body.isEmpty()) {
            try {
                JsonElement element = JsonParser.parseString(body);
                if (element.isJsonObject()) {
                    JsonObject object = element.getAsJsonObject();
                    if (object.has("message") && object.get("message").isJsonPrimitive()) {
                        message = object.get("message").getAsString();
                    }
                }
            } catch (RuntimeException ignored) {
                // The error body is not JSON; the status code is all there is.
            }
        }
        return new ApiException(code, message != null ? "status " + code + ": " + message : "status " + code,
            headers, body);
    }
}
